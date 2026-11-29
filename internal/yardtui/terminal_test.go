package yardtui

import (
	"bytes"
	"errors"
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
		{name: "unknown sequence swallowed", chunks: []string{"\x1b[1;5Cj"}, want: []Key{{Rune: 'j'}}},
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

func (c *loopCurator) Inventory() (preferences.Inventory, error) {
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
)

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
		curator *loopCurator
		keys    chan Key
		stop    chan struct{}
		wantErr string
	}{
		{name: "quit", curator: &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, keys: bufferedKeys(keys("q j"))},
		{name: "inventory error", curator: &loopCurator{inventoryErr: []error{storeDown}}, keys: bufferedKeys(nil), wantErr: "store unreadable"},
		{name: "panic", curator: &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}, acceptPanics: true}, keys: bufferedKeys(keys("2 a")), wantErr: "accept exploded"},
		{name: "stop", curator: &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, keys: make(chan Key), stop: closedStop},
		{name: "keys closed", curator: &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, keys: bufferedKeys(keys("j"))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := loop(tc.curator, tc.keys, nil, tc.stop, fixedSize(80, 24), &out, false)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("err = %v, want nil", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
			}
			output := out.String()
			if !strings.HasPrefix(output, enterSequence) || !strings.HasSuffix(output, leaveSequence) {
				t.Fatalf("output = %q, want it to start with %q and end with %q", output, enterSequence, leaveSequence)
			}
			if strings.Count(output, enterSequence) != 1 || strings.Count(output, leaveSequence) != 1 {
				t.Fatalf("output = %q, want one enter and one leave sequence", output)
			}
		})
	}
}

type writeLog struct{ writes []string }

func (w *writeLog) Write(p []byte) (int, error) {
	w.writes = append(w.writes, string(p))
	return len(p), nil
}

func TestLoopWritesWholeFrames(t *testing.T) {
	var out writeLog
	curator := &loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}
	if err := loop(curator, bufferedKeys(nil), nil, nil, fixedSize(60, 8), &out, false); err != nil {
		t.Fatal(err)
	}
	frame := "\033[H\033[K" + strings.Join(NewModel(fixtureInventory()).View(60, 8), "\r\n\033[K")
	if want := []string{enterSequence, frame, leaveSequence}; !reflect.DeepEqual(out.writes, want) {
		t.Fatalf("writes = %q, want %q", out.writes, want)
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
			if err := loop(tc.curator, bufferedKeys(keys("2 a")), nil, nil, fixedSize(120, 30), &out, false); err != nil {
				t.Fatal(err)
			}
			drawn := frames(out.String())
			if len(drawn) != 3 {
				t.Fatalf("frames = %d, want 3", len(drawn))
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
	if err := loop(curator, keyInput, resized, nil, size, &out, false); err != nil {
		t.Fatal(err)
	}
	drawn := frames(strings.TrimSuffix(out.String(), leaveSequence))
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
	if err := loop(curator, bufferedKeys(nil), nil, nil, fixedSize(120, 30), &out, true); err != nil {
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
		name string
		args []string
		want string
	}{
		{name: "pipes", args: nil, want: "hunkyard preferences yard needs an interactive terminal; use: hunkyard preferences list --json\n"},
		{name: "json accepted", args: []string{"--json", "--root", t.TempDir()}, want: "hunkyard preferences yard needs an interactive terminal; use: hunkyard preferences list --json\n"},
		{name: "positional argument", args: []string{"extra"}, want: "Usage: hunkyard preferences yard [--root PATH]\n"},
		{name: "unknown flag", args: []string{"--bogus"}, want: "Usage: hunkyard preferences yard [--root PATH]\n"},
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
			if code := Run(tc.args, in, out, &errOut); code != 2 {
				t.Fatalf("exit = %d, want 2", code)
			}
			if errOut.String() != tc.want {
				t.Fatalf("stderr = %q, want %q", errOut.String(), tc.want)
			}
		})
	}
}
