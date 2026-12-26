package termui

import (
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// escapeTimeout is how long an ESC waits for the rest of a sequence before it
// counts as the esc key.
const escapeTimeout = 50 * time.Millisecond

var controlKeys = map[byte]Key{
	'\r': {Name: "enter"},
	'\n': {Name: "enter"},
	0x7f: {Name: "backspace"},
	0x08: {Name: "backspace"},
	'\t': {Name: "tab"},
	0x03: {Name: "ctrl+c"},
}

// readInput sends every byte read from r on input and closes input when r
// fails or ends.
func readInput(r io.Reader, input chan<- byte) {
	defer close(input)
	buffer := make([]byte, 256)
	for {
		n, err := r.Read(buffer)
		for _, b := range buffer[:n] {
			input <- b
		}
		if err != nil {
			return
		}
	}
}

// decodeKeys turns raw bytes into keys and mouse events; a lone ESC becomes
// Key{Name:"esc"} after escapeTimeout. It closes keys when input closes.
func decodeKeys(input <-chan byte, keys chan<- Key) {
	defer close(keys)
	source := &byteSource{input: input}
	for {
		b, ok := source.next(0)
		if !ok {
			return
		}
		if key, ok := source.key(b); ok {
			keys <- key
		}
	}
}

type byteSource struct {
	input   <-chan byte
	unread  byte
	hasNext bool
	pasting bool // between the bracketed-paste start and end markers
}

// next returns the next byte. With a positive wait it gives up after wait;
// ok is false then, and when input is closed.
func (s *byteSource) next(wait time.Duration) (b byte, ok bool) {
	if s.hasNext {
		s.hasNext = false
		return s.unread, true
	}
	if wait <= 0 {
		b, ok = <-s.input
		return b, ok
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case b, ok = <-s.input:
		return b, ok
	case <-timer.C:
		return 0, false
	}
}

func (s *byteSource) putBack(b byte) {
	s.unread, s.hasNext = b, true
}

func (s *byteSource) key(b byte) (Key, bool) {
	if b == 0x1b {
		return s.escape()
	}
	if s.pasting {
		return s.pastedKey(b)
	}
	if key, ok := controlKeys[b]; ok {
		return key, true
	}
	if b < 0x20 {
		return Key{}, false
	}
	return s.runeKey(b)
}

// pastedKey keeps ctrl+c working, so a lost end marker cannot trap the user,
// and turns line breaks and tabs into spaces for a one-line text field.
func (s *byteSource) pastedKey(b byte) (Key, bool) {
	switch {
	case b == 0x03:
		return Key{Name: "ctrl+c"}, true
	case b == '\r' || b == '\n' || b == '\t':
		return Key{Rune: ' ', Pasted: true}, true
	case b < 0x20 || b == 0x7f:
		return Key{}, false
	}
	key, ok := s.runeKey(b)
	key.Pasted = true
	return key, ok
}

func (s *byteSource) runeKey(b byte) (Key, bool) {
	if b < utf8.RuneSelf {
		return Key{Rune: rune(b)}, true
	}
	return s.multiByteRune(b)
}

func (s *byteSource) escape() (Key, bool) {
	sequence, ok := s.readEscape()
	switch {
	case !ok:
		return Key{}, false
	case sequence.lone:
		return Key{Name: "esc"}, !s.pasting
	case sequence.final == '~' && sequence.params == "200":
		s.pasting = true
		return Key{}, false
	case sequence.final == '~' && sequence.params == "201":
		s.pasting = false
		return Key{}, false
	case sequence.csi && sequence.final == 'M' && sequence.params == "":
		s.skipLegacyMouse()
		return Key{}, false
	case s.pasting:
		return Key{}, false
	case strings.HasPrefix(sequence.params, "<"):
		return mouseKey(sequence.params, sequence.final)
	}
	key := sequenceKey(sequence.params, sequence.final)
	return key, key.Name != ""
}

// mouseKey decodes an SGR mouse report "ESC [ < b ; x ; y M": a left press
// or a wheel notch. Releases ("m"), motion, other buttons and presses with
// modifiers are dropped.
func mouseKey(params string, final byte) (Key, bool) {
	fields := strings.Split(strings.TrimPrefix(params, "<"), ";")
	if final != 'M' || len(fields) != 3 {
		return Key{}, false
	}
	numbers := [3]int{}
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil {
			return Key{}, false
		}
		numbers[i] = n
	}
	wheel, ok := map[int]int{0: 0, 64: -1, 65: 1}[numbers[0]]
	if !ok || numbers[1] < 1 || numbers[2] < 1 {
		return Key{}, false
	}
	return Key{Mouse: &Mouse{X: numbers[1] - 1, Y: numbers[2] - 1, Wheel: wheel}}, true
}

// skipLegacyMouse drops the three raw bytes of an X10 mouse report
// ("ESC [ M" then button, column and row), which a terminal without SGR
// reports sends; read as runes they would type into a text field.
func (s *byteSource) skipLegacyMouse() {
	for range 3 {
		if _, ok := s.next(escapeTimeout); !ok {
			return
		}
	}
}

type escapeSequence struct {
	params string
	final  byte
	csi    bool // "ESC [", not "ESC O"
	lone   bool // nothing followed the ESC in time, or another ESC did
}

// readEscape reads what follows an ESC: a CSI ("ESC [" parameters, final
// byte) or an SS3 ("ESC O" final byte). ok is false for anything else.
func (s *byteSource) readEscape() (sequence escapeSequence, ok bool) {
	b, ok := s.next(escapeTimeout)
	switch {
	case !ok:
		return escapeSequence{lone: true}, true
	case b == 0x1b:
		s.putBack(b)
		return escapeSequence{lone: true}, true
	case b == 'O':
		final, ok := s.next(escapeTimeout)
		return escapeSequence{final: final}, ok
	case b != '[':
		return escapeSequence{}, false
	}
	params := []byte{}
	for {
		b, ok := s.next(escapeTimeout)
		if !ok {
			return escapeSequence{}, false
		}
		if b >= 0x20 && b <= 0x3f {
			params = append(params, b)
			continue
		}
		return escapeSequence{params: string(params), final: b, csi: true}, true
	}
}

// sequenceKey names a CSI or SS3 key. A modifier follows the key's own
// number after ";" ("1;2A" is shift+up, "5;2~" shift+pgup): shift (2) on a
// key that moves gives "shift+" and its name; every other modified key is
// dropped.
func sequenceKey(params string, final byte) Key {
	number, modifier, modified := strings.Cut(params, ";")
	name := ""
	switch final {
	case 'A':
		name = "up"
	case 'B':
		name = "down"
	case 'C':
		name = "right"
	case 'D':
		name = "left"
	case 'H':
		name = "home"
	case 'F':
		name = "end"
	case '~':
		name = tildeKeys[number]
	}
	switch {
	case !modified:
		return Key{Name: name}
	case modifier == "2" && shiftable[name]:
		return Key{Name: "shift+" + name}
	}
	return Key{}
}

var (
	tildeKeys = map[string]string{"1": "home", "7": "home", "4": "end", "8": "end", "5": "pgup", "6": "pgdn"}
	shiftable = map[string]bool{"up": true, "down": true, "pgup": true, "pgdn": true, "home": true, "end": true}
)

func (s *byteSource) multiByteRune(lead byte) (Key, bool) {
	var length int
	switch {
	case lead >= 0xf0:
		length = 4
	case lead >= 0xe0:
		length = 3
	case lead >= 0xc0:
		length = 2
	default:
		return Key{}, false
	}
	encoded := []byte{lead}
	for len(encoded) < length {
		b, ok := s.next(escapeTimeout)
		if !ok {
			return Key{}, false
		}
		if b&0xc0 != 0x80 {
			s.putBack(b)
			return Key{}, false
		}
		encoded = append(encoded, b)
	}
	r, _ := utf8.DecodeRune(encoded)
	return Key{Rune: r}, r != utf8.RuneError
}

// Key is one keypress: a printable Rune, or a Name ("up", "down", "left",
// "right", "pgup", "pgdn", "home", "end", each of up, down, pgup, pgdn, home
// and end with "shift+" before it, "enter", "esc", "backspace", "tab",
// "ctrl+c"), or a Mouse event with the other fields empty. Pasted marks a
// Rune that arrived inside a bracketed paste; only a text field takes it,
// so pasted text never runs as commands.
type Key struct {
	Rune   rune
	Name   string
	Pasted bool
	Mouse  *Mouse
}

// Mouse is a press of the left button (Wheel 0) or one notch of the wheel
// (Wheel -1 up, 1 down) on cell X, Y, counted from 0 at the top left.
type Mouse struct{ X, Y, Wheel int }

func KeyName(k Key) string {
	if k.Name != "" {
		return k.Name
	}
	return string(k.Rune)
}

// KeyNamed is the Key a key name stands for, as KeyName would name it.
func KeyNamed(name string) Key {
	if runes := []rune(name); len(runes) == 1 {
		return Key{Rune: runes[0]}
	}
	return Key{Name: name}
}
