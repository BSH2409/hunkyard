package yardtui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

func TestDecodeKeys(t *testing.T) {
	tests := []struct {
		name   string
		chunks []string
		gap    time.Duration
		want   []Key
	}{
		{name: "rune", chunks: []string{"j"}, want: []Key{{Rune: 'j'}}},
		{name: "space", chunks: []string{" "}, want: []Key{{Rune: ' '}}},
		{name: "arrows", chunks: []string{"\x1b[A\x1b[B"}, want: []Key{{Name: "up"}, {Name: "down"}}},
		{name: "pages", chunks: []string{"\x1b[5~\x1b[6~"}, want: []Key{{Name: "pgup"}, {Name: "pgdn"}}},
		{name: "home and end", chunks: []string{"\x1b[H\x1b[F"}, want: []Key{{Name: "home"}, {Name: "end"}}},
		{name: "numbered home and end", chunks: []string{"\x1b[1~\x1b[4~"}, want: []Key{{Name: "home"}, {Name: "end"}}},
		{name: "enter", chunks: []string{"\r\n"}, want: []Key{{Name: "enter"}, {Name: "enter"}}},
		{name: "backspace", chunks: []string{"\x7f\x08"}, want: []Key{{Name: "backspace"}, {Name: "backspace"}}},
		{name: "tab", chunks: []string{"\t"}, want: []Key{{Name: "tab"}}},
		{name: "ctrl+c", chunks: []string{"\x03"}, want: []Key{{Name: "ctrl+c"}}},
		{name: "two-byte rune", chunks: []string{"é"}, want: []Key{{Rune: 'é'}}},
		{name: "invalid utf-8 dropped", chunks: []string{"\xff\x80\xc3j"}, want: []Key{{Rune: 'j'}}},
		{name: "left and right", chunks: []string{"\x1b[D\x1b[C\x1bOD\x1bOC"}, want: []Key{{Name: "left"}, {Name: "right"}, {Name: "left"}, {Name: "right"}}},
		{name: "unknown sequence swallowed", chunks: []string{"\x1b[15~j"}, want: []Key{{Rune: 'j'}}},
		{name: "shift+up", chunks: []string{"\x1b[1;2A"}, want: []Key{{Name: "shift+up"}}},
		{name: "shift+down", chunks: []string{"\x1b[1;2B"}, want: []Key{{Name: "shift+down"}}},
		{name: "shift+pgup", chunks: []string{"\x1b[5;2~"}, want: []Key{{Name: "shift+pgup"}}},
		{name: "shift+pgdn", chunks: []string{"\x1b[6;2~"}, want: []Key{{Name: "shift+pgdn"}}},
		{name: "shift+home", chunks: []string{"\x1b[1;2H"}, want: []Key{{Name: "shift+home"}}},
		{name: "shift+end", chunks: []string{"\x1b[1;2F"}, want: []Key{{Name: "shift+end"}}},
		{name: "shift+left and right swallowed", chunks: []string{"\x1b[1;2D\x1b[1;2Cj"}, want: []Key{{Rune: 'j'}}},
		{name: "ctrl, alt and other modifiers swallowed", chunks: []string{"\x1b[1;5A\x1b[1;3B\x1b[1;6A\x1b[5;5~\x1b[6;3~\x1b[1;5H\x1b[1;4Fj"}, want: []Key{{Rune: 'j'}}},
		{name: "shift on an unknown key swallowed", chunks: []string{"\x1b[15;2~j"}, want: []Key{{Rune: 'j'}}},
		{name: "left press", chunks: []string{"\x1b[<0;12;5M"}, want: []Key{{Mouse: &Mouse{X: 11, Y: 4}}}},
		{name: "wheel up and down", chunks: []string{"\x1b[<64;3;7M\x1b[<65;3;7M"}, want: []Key{{Mouse: &Mouse{X: 2, Y: 6, Wheel: -1}}, {Mouse: &Mouse{X: 2, Y: 6, Wheel: 1}}}},
		{name: "release swallowed", chunks: []string{"\x1b[<0;12;5mj"}, want: []Key{{Rune: 'j'}}},
		{name: "other buttons swallowed", chunks: []string{"\x1b[<1;1;1M\x1b[<2;1;1M\x1b[<66;1;1Mj"}, want: []Key{{Rune: 'j'}}},
		{name: "motion swallowed", chunks: []string{"\x1b[<32;4;4M\x1b[<35;4;4Mj"}, want: []Key{{Rune: 'j'}}},
		{name: "modifier variants swallowed", chunks: []string{"\x1b[<4;1;1M\x1b[<8;1;1M\x1b[<16;1;1M\x1b[<68;1;1M\x1b[<81;1;1Mj"}, want: []Key{{Rune: 'j'}}},
		{name: "malformed mouse swallowed", chunks: []string{"\x1b[<0;1M\x1b[<0;0;1M\x1b[<0;1;1;1M\x1b[<;1;1Mj"}, want: []Key{{Rune: 'j'}}},
		{name: "mouse split across chunks", chunks: []string{"\x1b[<", "0;12", ";5", "M"}, gap: 10 * time.Millisecond, want: []Key{{Mouse: &Mouse{X: 11, Y: 4}}}},
		{name: "legacy mouse bytes swallowed", chunks: []string{"\x1b[M !!j"}, want: []Key{{Rune: 'j'}}},
		{name: "keypad enter keeps what follows", chunks: []string{"\x1bOMjk"}, want: []Key{{Rune: 'j'}, {Rune: 'k'}}},
		{name: "lone escape", chunks: []string{"\x1b", "j"}, gap: 60 * time.Millisecond, want: []Key{{Name: "esc"}, {Rune: 'j'}}},
		{name: "slow sequence", chunks: []string{"\x1b", "[", "A"}, gap: 10 * time.Millisecond, want: []Key{{Name: "up"}}},
		{
			name:   "paste",
			chunks: []string{"\x1b[200~a\r\nb\tc\x1b[201~j"},
			want: []Key{
				{Rune: 'a', Pasted: true}, {Rune: ' ', Pasted: true}, {Rune: ' ', Pasted: true},
				{Rune: 'b', Pasted: true}, {Rune: ' ', Pasted: true}, {Rune: 'c', Pasted: true}, {Rune: 'j'},
			},
		},
		{name: "paste multi-byte rune", chunks: []string{"\x1b[200~é\x1b[201~"}, want: []Key{{Rune: 'é', Pasted: true}}},
		{name: "ctrl+c inside a paste", chunks: []string{"\x1b[200~x\x03"}, want: []Key{{Rune: 'x', Pasted: true}, {Name: "ctrl+c"}}},
		{name: "paste drops sequences", chunks: []string{"\x1b[200~\x1b[Ay\x1b[201~"}, want: []Key{{Rune: 'y', Pasted: true}}},
		{name: "paste drops mouse", chunks: []string{"\x1b[200~a\x1b[<0;12;5Mb\x1b[<0;12;5m\x1b[<65;1;1M\x1b[201~"}, want: []Key{{Rune: 'a', Pasted: true}, {Rune: 'b', Pasted: true}}},
		{name: "paste drops legacy mouse", chunks: []string{"\x1b[200~a\x1b[M !!b\x1b[201~"}, want: []Key{{Rune: 'a', Pasted: true}, {Rune: 'b', Pasted: true}}},
		{name: "paste drops controls", chunks: []string{"\x1b[200~\x7f\x01\x1by\x1b[201~"}, want: []Key{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := make(chan byte)
			go func() {
				defer close(input)
				for i, chunk := range tc.chunks {
					if i > 0 {
						time.Sleep(tc.gap)
					}
					for _, b := range []byte(chunk) {
						input <- b
					}
				}
			}()
			keys := make(chan Key, 16)
			decodeKeys(input, keys)
			got := []Key{}
			for key := range keys {
				got = append(got, key)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("keys = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestReadInputClosesAtEOF(t *testing.T) {
	input := make(chan byte, 4)
	readInput(strings.NewReader("ab"), input)
	got := []byte{}
	for b := range input {
		got = append(got, b)
	}
	if string(got) != "ab" {
		t.Fatalf("bytes = %q, want %q", got, "ab")
	}
}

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

func bufferedKeys(sequence []Key) chan Key {
	keys := make(chan Key, len(sequence))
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
		keys    []Key // nil: a key channel that stays open and empty
		stop    chan struct{}
		wantErr string
	}{
		{name: "quit", curator: loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, keys: keys("q j")},
		{name: "inventory error", curator: loopCurator{inventoryErr: []error{storeDown}}, keys: []Key{}, wantErr: "store unreadable"},
		{name: "panic", curator: loopCurator{inventories: []preferences.Inventory{fixtureInventory()}, acceptPanics: true}, keys: keys("2 a"), wantErr: "accept exploded"},
		{name: "stop", curator: loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, stop: closedStop},
		{name: "keys closed", curator: loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, keys: keys("j")},
	}
	modes := []string{"\033[?1049h", "\033[?25l", "\033[?2004h", "\033[?1000h", "\033[?1006h", "\033[?1006l", "\033[?1000l", "\033[?2004l", "\033[?25h", "\033[?1049l"}
	for _, tc := range tests {
		for _, mouse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s mouse %v", tc.name, mouse), func(t *testing.T) {
				keyInput := make(chan Key)
				if tc.keys != nil {
					keyInput = bufferedKeys(tc.keys)
				}
				curator := tc.curator
				var out bytes.Buffer
				err := loop(&curator, nil, tabSuggestions, keyInput, nil, tc.stop, fixedSize(80, 24), &out, false, mouse, nil)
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
		if err := loop(curator, nil, tabSuggestions, bufferedKeys(nil), nil, nil, fixedSize(60, 8), &out, false, mouse, nil); err != nil {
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
	rules, _ := NewModel(fixtureInventory()).Update(Key{Rune: '2'})
	row, _ := regionWith(rules.frame(120, 30), click{kind: clickRow, index: 0})
	notch := func(wheel int) Key { return Key{Mouse: &Mouse{X: row.middle(), Y: row.row, Wheel: wheel}} }
	down, _ := rules.Scrolled(row.middle(), row.row, 3, 120, 30)
	back, _ := down.Scrolled(row.middle(), row.row, -1, 120, 30)
	second, _ := regionWith(back.frame(120, 30), click{kind: clickRow, index: 1})
	clicked, _ := back.Clicked(second.middle(), second.row, 120, 30)
	sequence := []Key{{Rune: '2'}, notch(1), notch(1), notch(1), notch(-1), {Mouse: &Mouse{X: second.middle(), Y: second.row}}}
	var out bytes.Buffer
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	if err := loop(curator, nil, tabSuggestions, bufferedKeys(sequence), nil, nil, fixedSize(120, 30), &out, false, true, nil); err != nil {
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
	tab, _ := regionWith(suggestions, click{kind: clickKey, key: "2"})
	rules, _ := NewModel(fixtureInventory()).Update(Key{Rune: '2'})
	accept, _ := regionWith(rules.frame(120, 30), click{kind: clickKey, key: "a"})
	row, _ := regionWith(rules.frame(120, 30), click{kind: clickRow, index: 0})
	sequence := []Key{
		{Mouse: &Mouse{X: tab.middle(), Y: tab.row}},
		{Mouse: &Mouse{X: row.middle(), Y: row.row, Wheel: 1}},
		{Mouse: &Mouse{X: row.middle(), Y: row.row, Wheel: -1}},
		{Mouse: &Mouse{X: accept.middle(), Y: accept.row}},
	}
	var out bytes.Buffer
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	if err := loop(curator, nil, tabSuggestions, bufferedKeys(sequence), nil, nil, fixedSize(120, 30), &out, false, true, nil); err != nil {
		t.Fatal(err)
	}
	drawn := frames(strings.TrimSuffix(out.String(), mouseOff+leaveSequence))
	scrolled, _ := rules.Scrolled(row.middle(), row.row, 1, 120, 30)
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
			if err := loop(tc.curator, nil, tabSuggestions, bufferedKeys(keys("2 a")), nil, nil, fixedSize(120, 30), &out, false, true, nil); err != nil {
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
	keyInput := make(chan Key)
	resized := make(chan struct{})
	go func() {
		resized <- struct{}{}
		close(keyInput)
	}()
	var out bytes.Buffer
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	if err := loop(curator, nil, tabSuggestions, keyInput, resized, nil, size, &out, false, true, nil); err != nil {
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
	if err := loop(curator, nil, tabSuggestions, bufferedKeys(nil), nil, nil, fixedSize(120, 30), &out, true, false, nil); err != nil {
		t.Fatal(err)
	}
	colored := NewModel(fixtureInventory())
	colored.color = true
	if frame := "\033[H\033[K" + strings.Join(colored.View(120, 30), "\r\n\033[K"); !strings.Contains(out.String(), frame) {
		t.Fatalf("output does not hold the coloured frame:\n%q", out.String())
	}
	if !strings.Contains(out.String(), ansiRed+ansiReverse+"CONFLICT") {
		t.Fatalf("the coloured frame has no red CONFLICT")
	}
}

func TestColorEnabled(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"plain terminal", map[string]string{"TERM": "xterm-256color"}, true},
		{"no TERM", map[string]string{}, true},
		{"NO_COLOR set", map[string]string{"TERM": "xterm", "NO_COLOR": "1"}, false},
		{"NO_COLOR empty", map[string]string{"TERM": "xterm", "NO_COLOR": ""}, false},
		{"dumb terminal", map[string]string{"TERM": "dumb"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lookup := func(name string) (string, bool) {
				value, ok := tc.env[name]
				return value, ok
			}
			if got := colorEnabled(lookup); got != tc.want {
				t.Fatalf("colorEnabled = %v, want %v", got, tc.want)
			}
		})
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
			if code := Run(tc.command, tc.args, nil, in, out, &errOut); code != 2 {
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
	if err := loop(curator, nil, tabSuggestions, bufferedKeys([]Key{{Rune: '?'}}), nil, nil, fixedSize(120, 36), &out, false, false, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "maintenance: next in 9h") || !strings.Contains(out.String(), "auto polish: next in 5h") {
		t.Fatal("help does not say when auto polish runs")
	}
}
