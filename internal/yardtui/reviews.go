package yardtui

import (
	"context"
	"time"
)

type Reviews interface {
	List(ctx context.Context) ([]Review, error)
	// An error with an address means only the browser did not open.
	Open(review Review) (url string, err error)
}

const reviewRefresh = 5 * time.Second

// Reviews are listed and opened beside the loop, so a slow review never holds
// up a key.
type reviewCalls struct {
	source   Reviews
	ctx      context.Context
	cancel   context.CancelFunc
	listing  bool
	finished chan func(*session)
	due      *time.Ticker
}

func newReviewCalls(source Reviews) *reviewCalls {
	ctx, cancel := context.WithCancel(context.Background())
	// Buffered for a list and an open, so neither waits once the loop is gone.
	return &reviewCalls{source: source, ctx: ctx, cancel: cancel, finished: make(chan func(*session), 2), due: time.NewTicker(reviewRefresh)}
}

func (c *reviewCalls) close() {
	c.cancel()
	c.due.Stop()
}

func (c *reviewCalls) list() {
	if c.source == nil || c.listing {
		return
	}
	c.listing = true
	go func() {
		reviews, err := c.source.List(c.ctx)
		c.finished <- func(s *session) {
			c.listing = false
			s.model = s.model.ReviewsListed(reviews, err, time.Now())
		}
	}()
}

func (c *reviewCalls) open(review Review) {
	go func() {
		url, err := c.source.Open(review)
		c.finished <- func(s *session) {
			s.model = s.model.ReviewOpened(url, err)
			c.list()
		}
	}()
}

func (s *session) listOnToday() {
	if s.model.tab == tabToday {
		s.reviews.list()
	}
}
