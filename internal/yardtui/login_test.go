package yardtui

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// failedResolve is the model after A on the first suggestion ended with err.
func failedResolve(t *testing.T, err error) Model {
	t.Helper()
	m, effect := NewModel(fixtureInventory()).Update(termui.Key{Rune: 'A'})
	if effect == nil || effect.Kind != effectAdvise {
		t.Fatalf("A gave %+v, want an advise effect", effect)
	}
	m, _ = m.AdviceFinished(preferences.Advice{}, err)
	return m
}

func TestResolveOffersLoginOnlyForALoginFailure(t *testing.T) {
	loginFailure := &preferences.CurationError{Code: "not_logged_in", Message: "claude is not logged in or its login expired; log in with `claude auth login`"}
	tests := []struct {
		name       string
		err        error
		wantLogin  bool
		wantFooter string
	}{
		{name: "login failure", err: loginFailure, wantLogin: true, wantFooter: "l log in here"},
		{name: "other failure", err: &preferences.CurationError{Code: "adviser_failed", Message: "claude failed: overloaded"}},
		{name: "plain error", err: errors.New("boom")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := failedResolve(t, tc.err)
			screen := strings.Join(m.View(120, 34), "\n")
			if hasHint := strings.Contains(screen, " log in here"); hasHint != tc.wantLogin {
				t.Fatalf("footer offers login = %v, want %v:\n%s", hasHint, tc.wantLogin, screen)
			}
			next, effect := m.Update(termui.Key{Rune: 'l'})
			if gotLogin := effect != nil && effect.Kind == effectLogin; gotLogin != tc.wantLogin {
				t.Fatalf("l gave %+v, want login %v", effect, tc.wantLogin)
			}
			if next.resolve.phase != resolveOff {
				t.Fatalf("l left the result on screen (phase %d)", next.resolve.phase)
			}
		})
	}
}

func TestResolveLoginHintIsClickable(t *testing.T) {
	m := failedResolve(t, &preferences.CurationError{Code: "not_logged_in", Message: "claude is not logged in"})
	for _, r := range m.frame(120, 34).Regions {
		if r.Click.Kind == termui.ClickKey && r.Click.Key == "l" {
			if _, effect := m.Clicked(r.From, r.Row, 120, 34); effect == nil || effect.Kind != effectLogin {
				t.Fatalf("clicking the hint gave %+v, want a login effect", effect)
			}
			return
		}
	}
	t.Fatal("the frame has no clickable l hint")
}

func TestLoopRunsTheLogin(t *testing.T) {
	loginFailure := &preferences.CurationError{Code: "not_logged_in", Message: "claude is not logged in"}
	tests := []struct {
		name        string
		logIn       func(calls *int) func() error
		wantCalls   int
		wantMessage string
	}{
		{name: "logs in", logIn: func(calls *int) func() error { return func() error { *calls++; return nil } }, wantCalls: 1, wantMessage: "Logged in. Press A to resolve the item again."},
		{name: "login fails", logIn: func(calls *int) func() error {
			return func() error { *calls++; return errors.New("exit status 1") }
		}, wantCalls: 1, wantMessage: "Login did not finish: exit status 1"},
		{name: "no login here", logIn: func(*int) func() error { return nil }, wantMessage: "logging in here is not available"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
			curator.advise = func(context.Context, string, func(preferences.AdviceEvent)) (preferences.Advice, error) {
				return preferences.Advice{}, loginFailure
			}
			// l is pressed once the failure, and its hint, are on screen.
			keyInput := make(chan termui.Key)
			out := &hintWatcher{hint: " log in here", seen: make(chan struct{})}
			go func() {
				keyInput <- termui.Key{Rune: 'A'}
				<-out.seen
				keyInput <- termui.Key{Rune: 'l'}
				close(keyInput)
			}()
			if err := loop(curator, nil, tabSuggestions, &termui.Screen{Keys: keyInput, Size: fixedSize(120, 34), Out: out}, false, tc.logIn(&calls), nil); err != nil {
				t.Fatal(err)
			}
			drawn := frames(out.written.String())
			if last := drawn[len(drawn)-1]; calls != tc.wantCalls || !strings.Contains(last, tc.wantMessage) {
				t.Fatalf("calls = %d, want %d; last frame lacks %q:\n%s", calls, tc.wantCalls, tc.wantMessage, last)
			}
		})
	}
}

// hintWatcher is the loop's output; it closes seen when a frame holds hint.
type hintWatcher struct {
	written bytes.Buffer // not embedded: its WriteString would bypass Write
	hint    string
	seen    chan struct{}
	once    sync.Once
}

func (w *hintWatcher) Write(p []byte) (int, error) {
	if strings.Contains(string(p), w.hint) {
		w.once.Do(func() { close(w.seen) })
	}
	return w.written.Write(p)
}
