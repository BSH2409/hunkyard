package yardtui

import (
	"io"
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

// decodeKeys turns raw bytes into keys; a lone ESC becomes Key{Name:"esc"}
// after escapeTimeout. It closes keys when input closes.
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
	if key, ok := controlKeys[b]; ok {
		return key, true
	}
	switch {
	case b == 0x1b:
		return s.escape()
	case b < 0x20:
		return Key{}, false
	case b < utf8.RuneSelf:
		return Key{Rune: rune(b)}, true
	}
	return s.multiByteRune(b)
}

func (s *byteSource) escape() (Key, bool) {
	b, ok := s.next(escapeTimeout)
	switch {
	case !ok:
		return Key{Name: "esc"}, true
	case b == 0x1b:
		s.putBack(b)
		return Key{Name: "esc"}, true
	case b == '[':
		return s.controlSequence()
	case b == 'O':
		final, ok := s.next(escapeTimeout)
		if !ok {
			return Key{}, false
		}
		key := sequenceKey("", final)
		return key, key.Name != ""
	}
	return Key{}, false
}

// controlSequence reads the parameters and final byte after "ESC [".
func (s *byteSource) controlSequence() (Key, bool) {
	params := []byte{}
	for {
		b, ok := s.next(escapeTimeout)
		if !ok {
			return Key{}, false
		}
		if b >= 0x20 && b <= 0x3f {
			params = append(params, b)
			continue
		}
		key := sequenceKey(string(params), b)
		return key, key.Name != ""
	}
}

func sequenceKey(params string, final byte) Key {
	switch final {
	case 'A':
		return Key{Name: "up"}
	case 'B':
		return Key{Name: "down"}
	case 'H':
		return Key{Name: "home"}
	case 'F':
		return Key{Name: "end"}
	case '~':
		return Key{Name: tildeKeys[params]}
	}
	return Key{}
}

var tildeKeys = map[string]string{"1": "home", "7": "home", "4": "end", "8": "end", "5": "pgup", "6": "pgdn"}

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
