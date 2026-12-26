package termui

import (
	"reflect"
	"strings"
	"testing"
	"time"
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
