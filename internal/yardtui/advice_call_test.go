package yardtui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// screenLog is loop output the test reads while the loop writes it.
type screenLog struct {
	mu  sync.Mutex
	out strings.Builder
}

func (s *screenLog) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out.Write(p)
}

func (s *screenLog) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out.String()
}

// waitFor waits until the last frame drawn shows text.
func (s *screenLog) waitFor(t *testing.T, text string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		drawn := frames(s.String())
		if len(drawn) > 0 && strings.Contains(stripANSI(drawn[len(drawn)-1]), text) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no frame shows %q; last:\n%s", text, stripANSI(drawn[len(drawn)-1]))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// running starts loop on its own goroutine and returns the keys it reads
// and where its result arrives.
func running(c Curator, stop chan struct{}, out *screenLog) (chan<- termui.Key, <-chan error) {
	keyInput := make(chan termui.Key)
	result := make(chan error, 1)
	go func() {
		result <- loop(c, nil, tabSuggestions, &termui.Screen{Keys: keyInput, Stop: stop, Size: fixedSize(120, 34), Out: out, Mouse: true}, false, nil, nil)
	}()
	return keyInput, result
}

// runningOnToday is running opened on Today with reviews.
func runningOnToday(c Curator, reviews Reviews, stop chan struct{}, out *screenLog) (chan<- termui.Key, <-chan error) {
	keyInput := make(chan termui.Key)
	result := make(chan error, 1)
	go func() {
		result <- loop(c, reviews, tabToday, &termui.Screen{Keys: keyInput, Stop: stop, Size: fixedSize(120, 34), Out: out, Mouse: true}, false, nil, nil)
	}()
	return keyInput, result
}

func finishedLoop(t *testing.T, result <-chan error) {
	t.Helper()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not return")
	}
}

// blockingAdvise waits for ctx and reports that it was cancelled.
func blockingAdvise(cancelled chan<- error) func(context.Context, string, func(preferences.AdviceEvent)) (preferences.Advice, error) {
	return func(ctx context.Context, _ string, progress func(preferences.AdviceEvent)) (preferences.Advice, error) {
		progress(preferences.AdviceEvent{Kind: "thinking", Tokens: 7})
		<-ctx.Done()
		cancelled <- ctx.Err()
		return preferences.Advice{}, ctx.Err()
	}
}

func TestLoopStreamsAdviceWhileTheCallRuns(t *testing.T) {
	release := make(chan struct{})
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	curator.adviserLabel = testAdviser
	curator.advise = func(_ context.Context, key string, progress func(preferences.AdviceEvent)) (preferences.Advice, error) {
		progress(preferences.AdviceEvent{Kind: "thinking", Tokens: 40})
		progress(preferences.AdviceEvent{Kind: "note", Text: "Rule one says alpha"})
		progress(preferences.AdviceEvent{Kind: "note", Text: ", rule two says beta."})
		<-release
		progress(preferences.AdviceEvent{Kind: "note", Text: "\nLeaving it."})
		return preferences.Advice{SuggestionKey: key, Action: "leave", Reason: "They differ on purpose."}, nil
	}
	var out screenLog
	keyInput, result := running(curator, nil, &out)
	keyInput <- termui.Key{Rune: 'A'}
	out.waitFor(t, "Rule one says alpha, rule two says beta.")
	close(release)
	out.waitFor(t, "LEFT AS IS")
	out.waitFor(t, "Leaving it.")
	close(keyInput)
	finishedLoop(t, result)
}

func TestLoopStopsTheCall(t *testing.T) {
	cancelled := make(chan error, 1)
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	curator.adviserLabel, curator.advise = testAdviser, blockingAdvise(cancelled)
	var out screenLog
	keyInput, result := running(curator, nil, &out)
	keyInput <- termui.Key{Rune: 'A'}
	out.waitFor(t, "thinking… 7 tokens")
	keyInput <- termui.Key{Name: "esc"}
	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ctx err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("esc did not cancel the call")
	}
	out.waitFor(t, stoppedMessage)
	close(keyInput)
	finishedLoop(t, result)
}

func TestLoopQuitCancelsTheCall(t *testing.T) {
	for _, quit := range []string{"ctrl+c", "stop", "keys closed"} {
		t.Run(quit, func(t *testing.T) {
			cancelled := make(chan error, 1)
			curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
			curator.adviserLabel, curator.advise = testAdviser, blockingAdvise(cancelled)
			stop := make(chan struct{})
			var out screenLog
			keyInput, result := running(curator, stop, &out)
			keyInput <- termui.Key{Rune: 'A'}
			out.waitFor(t, "thinking…")
			switch quit {
			case "ctrl+c":
				keyInput <- termui.Key{Name: "ctrl+c"}
			case "stop":
				close(stop)
			default:
				close(keyInput)
			}
			finishedLoop(t, result)
			select {
			case <-cancelled:
			default:
				t.Fatal("the loop returned before the call was cancelled")
			}
			output := out.String()
			_, leave := screenSequences(true)
			if !strings.HasSuffix(output, leave) || strings.Count(output, leave) != 1 {
				t.Fatalf("output does not end with one leave sequence: %q", output[max(0, len(output)-80):])
			}
		})
	}
}

// orderedCurator records, in order, each inventory read, call and curation.
type orderedCurator struct {
	loopCurator
	mu    sync.Mutex
	order []string
}

func (c *orderedCurator) record(entry string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order = append(c.order, entry)
}

func (c *orderedCurator) Inventory(string) (preferences.Inventory, error) {
	c.record("Inventory")
	return c.loopCurator.Inventory("")
}

func (c *orderedCurator) SeparateRules(ids []string) (preferences.CurationResult, error) {
	c.record("SeparateRules")
	return preferences.CurationResult{}, nil
}

func (c *orderedCurator) IgnoreObservation(id string) (preferences.CurationResult, error) {
	c.record("IgnoreObservation")
	return preferences.CurationResult{}, nil
}

func TestLoopReloadsBeforeTheNextCall(t *testing.T) {
	curator := &orderedCurator{loopCurator: loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}}
	decisions := map[string]string{"conflict:1": "leave", "duplicate:1": "separate", "observation:1": "ignore"}
	curator.adviserLabel = testAdviser
	curator.advise = func(_ context.Context, key string, _ func(preferences.AdviceEvent)) (preferences.Advice, error) {
		curator.record("Advise " + key)
		return preferences.Advice{SuggestionKey: key, Action: decisions[key], Reason: "Fits."}, nil
	}
	var out screenLog
	keyInput, result := running(curator, nil, &out)
	keyInput <- termui.Key{Rune: '*'}
	out.waitFor(t, "Auto resolve: 2 applied, 1 left as is.")
	close(keyInput)
	finishedLoop(t, result)
	want := []string{
		"Inventory",
		"Advise conflict:1", "Inventory",
		"Advise duplicate:1", "SeparateRules", "Inventory",
		"Advise observation:1", "IgnoreObservation", "Inventory",
	}
	if !reflect.DeepEqual(curator.order, want) {
		t.Fatalf("order = %q\nwant    %q", curator.order, want)
	}
}

// slowCurator keeps rules separate only once the test releases it.
type slowCurator struct {
	loopCurator
	release chan struct{}
}

func (c *slowCurator) SeparateRules(ids []string) (preferences.CurationResult, error) {
	<-c.release
	return preferences.CurationResult{}, nil
}

func TestLoopShowsTheDecisionWhileItApplies(t *testing.T) {
	curator := &slowCurator{loopCurator: loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, release: make(chan struct{})}
	curator.adviserLabel = testAdviser
	curator.advise = func(_ context.Context, key string, _ func(preferences.AdviceEvent)) (preferences.Advice, error) {
		return preferences.Advice{SuggestionKey: key, Action: "separate", Reason: "They differ."}, nil
	}
	var out screenLog
	keyInput, result := running(curator, nil, &out)
	keyInput <- termui.Key{Rune: 'j'}
	keyInput <- termui.Key{Rune: 'A'}
	out.waitFor(t, "APPLIED  keep separate")
	close(curator.release)
	out.waitFor(t, "any key continues")
	close(keyInput)
	finishedLoop(t, result)
}

func TestLoopShowsAMissingAdviser(t *testing.T) {
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	curator.adviserErr = errors.New("no claude or codex CLI found; install one or set preferences_adviser in ~/.hunkyard.config.json")
	var out screenLog
	keyInput, result := running(curator, nil, &out)
	keyInput <- termui.Key{Rune: 'A'}
	out.waitFor(t, "no claude or codex CLI found")
	close(keyInput)
	finishedLoop(t, result)
}

func note(text string) preferences.AdviceEvent {
	return preferences.AdviceEvent{Kind: "note", Text: text}
}

func thinking(tokens int) preferences.AdviceEvent {
	return preferences.AdviceEvent{Kind: "thinking", Tokens: tokens}
}

func TestQueuedEvent(t *testing.T) {
	tests := []struct {
		name  string
		queue []preferences.AdviceEvent
		event preferences.AdviceEvent
		want  []preferences.AdviceEvent
	}{
		{"room", []preferences.AdviceEvent{note("a")}, thinking(3), []preferences.AdviceEvent{note("a"), thinking(3)}},
		{"a note joins the last note", []preferences.AdviceEvent{note("a"), note("b"), thinking(3)}, note("c"), []preferences.AdviceEvent{note("a"), note("bc"), thinking(3)}},
		{"a total replaces the last total", []preferences.AdviceEvent{thinking(1), note("a"), thinking(2)}, thinking(9), []preferences.AdviceEvent{thinking(1), note("a"), thinking(9)}},
		{"a note takes a total's place", []preferences.AdviceEvent{thinking(1), thinking(2), thinking(3)}, note("a"), []preferences.AdviceEvent{thinking(1), thinking(2), note("a")}},
		{"a total behind notes is dropped", []preferences.AdviceEvent{note("a"), note("b"), note("c")}, thinking(9), []preferences.AdviceEvent{note("a"), note("b"), note("c")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := queuedEvent(append([]preferences.AdviceEvent{}, tc.queue...), tc.event, 3); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("queue = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAdviceCallLosesNoNoteText(t *testing.T) {
	var want strings.Builder
	curator := &fakeCurator{advise: func(_ context.Context, key string, progress func(preferences.AdviceEvent)) (preferences.Advice, error) {
		for i := range 10 * progressCapacity {
			progress(thinking(i))
			text := strings.Repeat(string(rune('a'+i%26)), 1+i%3)
			want.WriteString(text)
			progress(note(text))
		}
		return preferences.Advice{SuggestionKey: key, Action: "leave"}, nil
	}}
	call := startAdviceCall(curator, "duplicate:1")
	defer call.stop()
	<-call.done()
	events := call.drain()
	var got strings.Builder
	for _, event := range events {
		got.WriteString(event.Text)
	}
	if len(events) > progressCapacity || got.String() != want.String() {
		t.Fatalf("%d events carry %d of %d note bytes", len(events), got.Len(), want.Len())
	}
}

func TestAdvisingStoreWithoutAnAdviser(t *testing.T) {
	problem := errors.New("no claude or codex CLI found")
	store := &advisingStore{problem: problem}
	if _, err := store.Advise(context.Background(), "duplicate:1", nil); !errors.Is(err, problem) {
		t.Fatalf("Advise err = %v, want %v", err, problem)
	}
	if label, err := store.AdviserLabel(); label != "" || !errors.Is(err, problem) {
		t.Fatalf("AdviserLabel = %q, %v", label, err)
	}
	if command := store.loginCommand(); command != nil {
		t.Fatalf("loginCommand = %v, want none without an adviser", command.Args)
	}
	labelled := &advisingStore{adviser: preferences.Adviser{Host: "codex", Model: "gpt-5.5", Effort: "low"}}
	if label, err := labelled.AdviserLabel(); label != "codex · gpt-5.5 · low" || err != nil {
		t.Fatalf("AdviserLabel = %q, %v", label, err)
	}
}

func TestRunNowRefusesWithoutAMaintenanceHost(t *testing.T) {
	if !preferences.SupportedPlatform {
		t.Skip("preferences are unsupported on this platform")
	}
	store, err := preferences.Open(preferences.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	advising := &advisingStore{Store: store}
	for _, job := range []string{preferences.JobMaintenance, preferences.JobPolish} {
		if err := advising.RunNow(job); err == nil || !strings.Contains(err.Error(), "preferences_maintenance.host") {
			t.Errorf("%s: err = %v", job, err)
		}
	}
	if label := advising.MaintenanceLabel(0); label != "off" {
		t.Errorf("maintenance label %q", label)
	}
}
