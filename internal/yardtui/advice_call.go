package yardtui

import (
	"context"
	"sync"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

const (
	// progressCapacity is how many events wait for the loop before a new
	// note joins the last queued one.
	progressCapacity = 64
	// quitWait is how long quitting waits for a cancelled call to stop its
	// CLI process.
	quitWait = time.Second
)

// advisingStore is the store with the adviser Run resolved from the global
// config and PATH, as the Curator the loop takes.
type advisingStore struct {
	*preferences.Store
	adviser preferences.Adviser
	problem error // why there is no adviser
}

func (s advisingStore) Advise(ctx context.Context, suggestionKey string, progress func(preferences.AdviceEvent)) (preferences.Advice, error) {
	if s.problem != nil {
		return preferences.Advice{}, s.problem
	}
	return s.Store.Advise(ctx, s.adviser, suggestionKey, progress)
}

func (s advisingStore) AdviserLabel() (string, error) {
	if s.problem != nil {
		return "", s.problem
	}
	return s.adviser.Label(), nil
}

type adviceResult struct {
	advice preferences.Advice
	err    error
}

// adviceCall is one Advise running on its own goroutine. Its events wait
// in a queue the loop drains, so a slow terminal never stalls the CLI's
// stream. A nil call has no channels to wait on.
type adviceCall struct {
	cancel   context.CancelFunc
	started  time.Time
	ticker   *time.Ticker
	notify   chan struct{}
	finished chan adviceResult

	mu     sync.Mutex
	queued []preferences.AdviceEvent
}

func startAdviceCall(c Curator, suggestionKey string) *adviceCall {
	ctx, cancel := context.WithCancel(context.Background())
	call := &adviceCall{
		cancel:   cancel,
		started:  time.Now(),
		ticker:   time.NewTicker(time.Second),
		notify:   make(chan struct{}, 1),
		finished: make(chan adviceResult, 1),
	}
	go func() {
		advice, err := c.Advise(ctx, suggestionKey, call.push)
		call.finished <- adviceResult{advice, err}
	}()
	return call
}

// push queues event and wakes the loop without waiting for it.
func (call *adviceCall) push(event preferences.AdviceEvent) {
	call.mu.Lock()
	call.queued = queuedEvent(call.queued, event, progressCapacity)
	call.mu.Unlock()
	select {
	case call.notify <- struct{}{}:
	default:
	}
}

// queuedEvent adds event to queue. A full queue loses no note text: a note
// joins the last queued note, and a thinking total replaces the last queued
// one. A note with no note queued takes the newest total's place, and a
// total with none queued is dropped, since the queued notes hide it.
func queuedEvent(queue []preferences.AdviceEvent, event preferences.AdviceEvent, capacity int) []preferences.AdviceEvent {
	if len(queue) < capacity {
		return append(queue, event)
	}
	for i := len(queue) - 1; i >= 0; i-- {
		if queue[i].Kind == event.Kind {
			queue[i].Text += event.Text
			queue[i].Tokens = event.Tokens
			return queue
		}
	}
	if event.Kind == "note" {
		queue[len(queue)-1] = event
	}
	return queue
}

// drain takes every queued event, oldest first.
func (call *adviceCall) drain() []preferences.AdviceEvent {
	call.mu.Lock()
	defer call.mu.Unlock()
	events := call.queued
	call.queued = nil
	return events
}

func (call *adviceCall) notified() <-chan struct{} {
	if call == nil {
		return nil
	}
	return call.notify
}

func (call *adviceCall) done() <-chan adviceResult {
	if call == nil {
		return nil
	}
	return call.finished
}

func (call *adviceCall) ticks() <-chan time.Time {
	if call == nil {
		return nil
	}
	return call.ticker.C
}

func (call *adviceCall) seconds() int {
	return int(time.Since(call.started) / time.Second)
}

// stop cancels the call, which kills its CLI process, and stops its ticker.
// Its goroutine ends on its own; nothing waits for what it sends.
func (call *adviceCall) stop() {
	if call == nil {
		return
	}
	call.cancel()
	call.ticker.Stop()
}

// abandon stops the call and gives it a moment to end its CLI process, so
// quitting the Yard does not leave the process running.
func (call *adviceCall) abandon() {
	if call == nil {
		return
	}
	call.stop()
	timer := time.NewTimer(quitWait)
	defer timer.Stop()
	select {
	case <-call.finished:
	case <-timer.C:
	}
}
