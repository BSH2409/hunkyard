package yardtui

import (
	"context"
	"time"
)

// Reviews is the reviews on this machine, which Today lists and opens.
type Reviews interface {
	// List is every running and paused review, newest activity first.
	List(ctx context.Context) ([]Review, error)
	// Open opens review in the browser, resuming it first when it is
	// paused, and returns its address. An error with an address means only
	// the browser did not open.
	Open(review Review) (url string, err error)
}

// reviewRefresh is how often Today lists the reviews again while it shows.
const reviewRefresh = 5 * time.Second

// reviewCalls lists and opens reviews beside the loop, so a slow review
// never holds up a key. At most one list runs at a time.
type reviewCalls struct {
	source  Reviews // nil without reviews
	ctx     context.Context
	cancel  context.CancelFunc
	listing bool
	// finished has the change a call that ended makes to the session.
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

// list starts a list unless one runs.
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

// open starts opening review; the model asks for one at a time.
func (c *reviewCalls) open(review Review) {
	go func() {
		url, err := c.source.Open(review)
		c.finished <- func(s *session) {
			s.model = s.model.ReviewOpened(url, err)
			c.list()
		}
	}()
}

// listOnToday lists the reviews again while Today shows.
func (s *session) listOnToday() {
	if s.model.tab == tabToday {
		s.reviews.list()
	}
}
