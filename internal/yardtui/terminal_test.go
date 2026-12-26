package yardtui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

type loopCurator struct {
	fakeCurator
	inventories  []preferences.Inventory
	inventoryErr []error
	acceptPanics bool
	acceptErr    error
	reads        int
}

func (c *loopCurator) Inventory(string) (preferences.Inventory, error) {
	read := c.reads
	c.reads++
	if read < len(c.inventoryErr) && c.inventoryErr[read] != nil {
		return preferences.Inventory{}, c.inventoryErr[read]
	}
	return c.inventories[min(read, len(c.inventories)-1)], nil
}

func (c *loopCurator) AcceptRule(id string) (preferences.CurationResult, error) {
	if c.acceptPanics {
		panic("accept exploded")
	}
	c.calls = append(c.calls, "AcceptRule "+id)
	return preferences.CurationResult{}, c.acceptErr
}

const (
	enterSequence = "\033[?1049h\033[?25l\033[?2004h"
	leaveSequence = "\033[?2004l\033[?25h\033[?1049l"
	mouseOn       = "\033[?1000h\033[?1006h"
	mouseOff      = "\033[?1006l\033[?1000l"
)

// screenSequences is what loop writes first and last, with mouse reporting
// on or off.
func screenSequences(mouse bool) (enter, leave string) {
	if mouse {
		return enterSequence + mouseOn, mouseOff + leaveSequence
	}
	return enterSequence, leaveSequence
}

func fixedSize(width, height int) func() (int, int) {
	return func() (int, int) { return width, height }
}

func bufferedKeys(sequence []termui.Key) chan termui.Key {
	keys := make(chan termui.Key, len(sequence))
	for _, key := range sequence {
		keys <- key
	}
	close(keys)
	return keys
}

// frames splits loop output into the frames drawn after the enter sequence.
func frames(output string) []string {
	parts := strings.Split(output, "\033[H")
	return parts[1:]
}

func TestLoopRestoresTerminal(t *testing.T) {
	storeDown := errors.New("store unreadable")
	closedStop := make(chan struct{})
	close(closedStop)
	tests := []struct {
		name    string
		curator loopCurator
		keys    []termui.Key // nil: a key channel that stays open and empty
		stop    chan struct{}
		wantErr string
	}{
		{name: "quit", curator: loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, keys: keys("q j")},
		{name: "inventory error", curator: loopCurator{inventoryErr: []error{storeDown}}, keys: []termui.Key{}, wantErr: "store unreadable"},
		{name: "panic", curator: loopCurator{inventories: []preferences.Inventory{fixtureInventory()}, acceptPanics: true}, keys: keys("2 a"), wantErr: "accept exploded"},
		{name: "stop", curator: loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, stop: closedStop},
		{name: "keys closed", curator: loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, keys: keys("j")},
	}
	modes := []string{"\033[?1049h", "\033[?25l", "\033[?2004h", "\033[?1000h", "\033[?1006h", "\033[?1006l", "\033[?1000l", "\033[?2004l", "\033[?25h", "\033[?1049l"}
	for _, tc := range tests {
		for _, mouse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s mouse %v", tc.name, mouse), func(t *testing.T) {
				keyInput := make(chan termui.Key)
				if tc.keys != nil {
					keyInput = bufferedKeys(tc.keys)
				}
				curator := tc.curator
				var out bytes.Buffer
				err := loop(&curator, nil, tabSuggestions, &termui.Screen{Keys: keyInput, Stop: tc.stop, Size: fixedSize(80, 24), Out: &out, Mouse: mouse}, false, nil, nil)
				switch {
				case tc.wantErr == "" && err != nil:
					t.Fatalf("err = %v, want nil", err)
				case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
					t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
				}
				output := out.String()
				enter, leave := screenSequences(mouse)
				if !strings.HasPrefix(output, enter) || !strings.HasSuffix(output, leave) {
					t.Fatalf("output = %q, want it to start with %q and end with %q", output, enter, leave)
				}
				for _, mode := range modes {
					want := 1
					if !mouse && strings.HasPrefix(mode, "\033[?100") {
						want = 0
					}
					if got := strings.Count(output, mode); got != want {
						t.Fatalf("output has %q %d times, want %d: %q", mode, got, want, output)
					}
				}
			})
		}
	}
}

type writeLog struct{ writes []string }

func (w *writeLog) Write(p []byte) (int, error) {
	w.writes = append(w.writes, string(p))
	return len(p), nil
}

func TestLoopWritesWholeFrames(t *testing.T) {
	for _, mouse := range []bool{false, true} {
		var out writeLog
		curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
		if err := loop(curator, nil, tabSuggestions, &termui.Screen{Keys: bufferedKeys(nil), Size: fixedSize(60, 8), Out: &out, Mouse: mouse}, false, nil, nil); err != nil {
			t.Fatal(err)
		}
		frame := "\033[H\033[K" + strings.Join(NewModel(fixtureInventory()).View(60, 8), "\r\n\033[K")
		enter, leave := screenSequences(mouse)
		if want := []string{enter, frame, leave}; !reflect.DeepEqual(out.writes, want) {
			t.Fatalf("mouse %v: writes = %q, want %q", mouse, out.writes, want)
		}
	}
}

func TestLoopMergesQueuedWheelNotches(t *testing.T) {
	rules, _ := NewModel(fixtureInventory()).Update(termui.Key{Rune: '2'})
	row, _ := regionWith(rules.frame(120, 30), termui.Click{Kind: termui.ClickRow, Index: 0})
	notch := func(wheel int) termui.Key {
		return termui.Key{Mouse: &termui.Mouse{X: middle(row), Y: row.Row, Wheel: wheel}}
	}
	down, _ := rules.Scrolled(middle(row), row.Row, 3, 120, 30)
	back, _ := down.Scrolled(middle(row), row.Row, -1, 120, 30)
	second, _ := regionWith(back.frame(120, 30), termui.Click{Kind: termui.ClickRow, Index: 1})
	clicked, _ := back.Clicked(middle(second), second.Row, 120, 30)
	sequence := []termui.Key{{Rune: '2'}, notch(1), notch(1), notch(1), notch(-1), {Mouse: &termui.Mouse{X: middle(second), Y: second.Row}}}
	var out bytes.Buffer
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	if err := loop(curator, nil, tabSuggestions, &termui.Screen{Keys: bufferedKeys(sequence), Size: fixedSize(120, 30), Out: &out, Mouse: true}, false, nil, nil); err != nil {
		t.Fatal(err)
	}
	drawn := frames(strings.TrimSuffix(out.String(), mouseOff+leaveSequence))
	want := func(m Model) string { return "\033[K" + strings.Join(m.View(120, 30), "\r\n\033[K") }
	if len(drawn) != 5 || drawn[2] != want(down) || drawn[3] != want(back) {
		t.Fatalf("frames = %d, want 5: three notches down drawn once, then the notch back up, then the click", len(drawn))
	}
	if drawn[4] != want(clicked) || clicked.ruleCursor != 1 {
		t.Fatalf("the click after the scroll was lost or hit the wrong row (cursor %d)", clicked.ruleCursor)
	}
}

func TestLoopTakesClicksAndWheel(t *testing.T) {
	suggestions := NewModel(fixtureInventory()).frame(120, 30)
	tab, _ := regionWith(suggestions, termui.Click{Kind: termui.ClickKey, Key: "2"})
	rules, _ := NewModel(fixtureInventory()).Update(termui.Key{Rune: '2'})
	accept, _ := regionWith(rules.frame(120, 30), termui.Click{Kind: termui.ClickKey, Key: "a"})
	row, _ := regionWith(rules.frame(120, 30), termui.Click{Kind: termui.ClickRow, Index: 0})
	sequence := []termui.Key{
		{Mouse: &termui.Mouse{X: middle(tab), Y: tab.Row}},
		{Mouse: &termui.Mouse{X: middle(row), Y: row.Row, Wheel: 1}},
		{Mouse: &termui.Mouse{X: middle(row), Y: row.Row, Wheel: -1}},
		{Mouse: &termui.Mouse{X: middle(accept), Y: accept.Row}},
	}
	var out bytes.Buffer
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	if err := loop(curator, nil, tabSuggestions, &termui.Screen{Keys: bufferedKeys(sequence), Size: fixedSize(120, 30), Out: &out, Mouse: true}, false, nil, nil); err != nil {
		t.Fatal(err)
	}
	drawn := frames(strings.TrimSuffix(out.String(), mouseOff+leaveSequence))
	scrolled, _ := rules.Scrolled(middle(row), row.Row, 1, 120, 30)
	if len(drawn) != 6 || drawn[2] != "\033[K"+strings.Join(scrolled.View(120, 30), "\r\n\033[K") {
		t.Fatalf("frames = %d, want 6 with the wheel moving the selection", len(drawn))
	}
	if !reflect.DeepEqual(curator.calls, []string{"AcceptRule r-cand"}) || !strings.Contains(drawn[5], "Rule accepted.") {
		t.Fatalf("calls = %q, want one accept from the clicked hint", curator.calls)
	}
}

func TestLoopShowsRefusalAndReloads(t *testing.T) {
	refusal := &preferences.CurationError{Code: "unknown_rule", Message: "No rule has the ID r-cand.", RuleID: "r-cand"}
	tests := []struct {
		name        string
		curator     *loopCurator
		wantMessage string
	}{
		{
			name:        "refusal",
			curator:     &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}, acceptErr: refusal},
			wantMessage: "No rule has the ID r-cand.",
		},
		{
			name:        "accepted",
			curator:     &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}},
			wantMessage: "Rule accepted.",
		},
		{
			name:        "reload fails",
			curator:     &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}, inventoryErr: []error{nil, errors.New("generation unreadable")}},
			wantMessage: "generation unreadable",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := loop(tc.curator, nil, tabSuggestions, &termui.Screen{Keys: bufferedKeys(keys("2 a")), Size: fixedSize(120, 30), Out: &out, Mouse: true}, false, nil, nil); err != nil {
				t.Fatal(err)
			}
			drawn := frames(out.String())
			if len(drawn) != 4 || !strings.Contains(drawn[2], "Accepting the rule…") {
				t.Fatalf("frames = %d, want 4 with the accept shown as running before its result", len(drawn))
			}
			last := drawn[len(drawn)-1]
			if !strings.Contains(last, tc.wantMessage) || !strings.Contains(last, "Directive of r-cand") {
				t.Fatalf("last frame = %q, want %q and the rule list", last, tc.wantMessage)
			}
			if tc.curator.reads != 2 || !reflect.DeepEqual(tc.curator.calls, []string{"AcceptRule r-cand"}) {
				t.Fatalf("Inventory reads = %d, calls = %q; want 2 and one accept", tc.curator.reads, tc.curator.calls)
			}
		})
	}
}

func TestLoopRedrawsOnResize(t *testing.T) {
	sizes := [][2]int{{80, 24}, {40, 10}}
	calls := 0
	size := func() (int, int) {
		current := sizes[min(calls, len(sizes)-1)]
		calls++
		return current[0], current[1]
	}
	keyInput := make(chan termui.Key)
	resized := make(chan struct{})
	go func() {
		resized <- struct{}{}
		close(keyInput)
	}()
	var out bytes.Buffer
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	if err := loop(curator, nil, tabSuggestions, &termui.Screen{Keys: keyInput, Resized: resized, Size: size, Out: &out, Mouse: true}, false, nil, nil); err != nil {
		t.Fatal(err)
	}
	drawn := frames(strings.TrimSuffix(out.String(), mouseOff+leaveSequence))
	if len(drawn) != 2 {
		t.Fatalf("frames = %d, want 2", len(drawn))
	}
	resizedLines := strings.Split(strings.TrimPrefix(drawn[1], "\033[K"), "\r\n\033[K")
	if want := NewModel(fixtureInventory()).View(40, 10); !reflect.DeepEqual(resizedLines, want) {
		t.Fatalf("frame after resize = %q, want %q", resizedLines, want)
	}
}

func TestLoopDrawsInColorWhenAsked(t *testing.T) {
	var out bytes.Buffer
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	if err := loop(curator, nil, tabSuggestions, &termui.Screen{Keys: bufferedKeys(nil), Size: fixedSize(120, 30), Out: &out}, true, nil, nil); err != nil {
		t.Fatal(err)
	}
	colored := NewModel(fixtureInventory())
	colored.color = true
	if frame := "\033[H\033[K" + strings.Join(colored.View(120, 30), "\r\n\033[K"); !strings.Contains(out.String(), frame) {
		t.Fatalf("output does not hold the coloured frame:\n%q", out.String())
	}
	if !strings.Contains(out.String(), termui.AttrRed+termui.AttrReverse+"CONFLICT") {
		t.Fatalf("the coloured frame has no red CONFLICT")
	}
}

func TestRunNeedsTerminal(t *testing.T) {
	tests := []struct {
		name    string
		command Command
		args    []string
		want    string
	}{
		{name: "home", command: HomeCommand, want: "hunkyard yard needs an interactive terminal; use: hunkyard inbox --json\n"},
		{name: "home usage", command: HomeCommand, args: []string{"extra"}, want: "Usage: hunkyard yard [--root PATH] [--no-mouse]\n"},
		{name: "pipes", command: PreferencesCommand, args: nil, want: "hunkyard preferences yard needs an interactive terminal; use: hunkyard preferences list --json\n"},
		{name: "json accepted", command: PreferencesCommand, args: []string{"--json", "--root", t.TempDir()}, want: "hunkyard preferences yard needs an interactive terminal; use: hunkyard preferences list --json\n"},
		{name: "no-mouse accepted", command: PreferencesCommand, args: []string{"--no-mouse", "--root", t.TempDir()}, want: "hunkyard preferences yard needs an interactive terminal; use: hunkyard preferences list --json\n"},
		{name: "positional argument", command: PreferencesCommand, args: []string{"extra"}, want: "Usage: hunkyard preferences yard [--root PATH] [--no-mouse]\n"},
		{name: "unknown flag", command: PreferencesCommand, args: []string{"--bogus"}, want: "Usage: hunkyard preferences yard [--root PATH] [--no-mouse]\n"},
		{name: "no-mouse takes no value", command: PreferencesCommand, args: []string{"--no-mouse=maybe"}, want: "Usage: hunkyard preferences yard [--root PATH] [--no-mouse]\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in, out, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			defer out.Close()
			var errOut bytes.Buffer
			if code := Run(tc.command, tc.args, nil, nil, in, out, &errOut); code != 2 {
				t.Fatalf("exit = %d, want 2", code)
			}
			if errOut.String() != tc.want {
				t.Fatalf("stderr = %q, want %q", errOut.String(), tc.want)
			}
		})
	}
}

// TestLoopShowsAutoPolishInHelp reads when automatic maintenance and auto
// polish run from the curator at start, for help's last lines.
func TestLoopShowsAutoPolishInHelp(t *testing.T) {
	var out bytes.Buffer
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	if err := loop(curator, nil, tabSuggestions, &termui.Screen{Keys: bufferedKeys([]termui.Key{{Rune: '?'}}), Size: fixedSize(120, 36), Out: &out}, false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "maintenance: next in 9h") || !strings.Contains(out.String(), "auto polish: next in 5h") {
		t.Fatal("help does not say when auto polish runs")
	}
}
