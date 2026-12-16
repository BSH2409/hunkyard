// Package vectors turns text into a meaning vector with a static embedding
// model (Model2Vec potion-base-8M, MIT licence): a BERT word-piece
// tokenizer and one vector per piece, averaged and normalized. The table
// is embedded and read in place, so a hook process pays nothing to load
// it; encoding a prompt takes microseconds and never leaves the machine.
package vectors

import (
	_ "embed"
	"encoding/binary"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"
)

//go:embed potion-base-8M.hyvec
var table []byte

// maxPieces is the model's truncation, as Model2Vec applies it.
const maxPieces = 512

// maxWordRunes turns a longer word into the unknown piece, as BERT does.
const maxWordRunes = 100

type model struct {
	pieces, dim, unknown int
	offsets, ids         []byte
	text                 []byte
	scales               []byte
	weights              []byte
}

var (
	loaded   model
	loadOnce sync.Once
)

func load() *model {
	loadOnce.Do(func() {
		if len(table) < 20 || string(table[:6]) != "HYVEC1" {
			return
		}
		m := model{
			pieces:  int(binary.LittleEndian.Uint32(table[8:])),
			dim:     int(binary.LittleEndian.Uint32(table[12:])),
			unknown: int(binary.LittleEndian.Uint32(table[16:])),
		}
		at := 20
		m.offsets = table[at : at+4*(m.pieces+1)]
		at += len(m.offsets)
		m.ids = table[at : at+4*m.pieces]
		at += len(m.ids)
		textLen := int(binary.LittleEndian.Uint32(m.offsets[4*m.pieces:]))
		m.text = table[at : at+textLen]
		at += textLen
		m.scales = table[at : at+4*m.pieces]
		at += len(m.scales)
		m.weights = table[at : at+m.pieces*m.dim]
		loaded = m
	})
	if loaded.pieces == 0 {
		return nil
	}
	return &loaded
}

// Dimensions is the length of every vector Encode returns.
func Dimensions() int {
	if m := load(); m != nil {
		return m.dim
	}
	return 0
}

func (m *model) piece(i int) string {
	start := binary.LittleEndian.Uint32(m.offsets[4*i:])
	end := binary.LittleEndian.Uint32(m.offsets[4*i+4:])
	return string(m.text[start:end])
}

// lookup is the id of a word piece, or -1.
func (m *model) lookup(p string) int {
	i := sort.Search(m.pieces, func(i int) bool { return m.piece(i) >= p })
	if i < m.pieces && m.piece(i) == p {
		return int(binary.LittleEndian.Uint32(m.ids[4*i:]))
	}
	return -1
}

// Encode is text's normalized meaning vector; the zero vector for text
// with no known pieces.
func Encode(text string) []float32 {
	m := load()
	if m == nil {
		return nil
	}
	sum := make([]float64, m.dim)
	count := 0
	for _, id := range m.tokenize(text) {
		if id == m.unknown {
			continue
		}
		scale := float64(math.Float32frombits(binary.LittleEndian.Uint32(m.scales[4*id:])))
		row := m.weights[id*m.dim : (id+1)*m.dim]
		for j, w := range row {
			sum[j] += float64(int8(w)) * scale
		}
		count++
	}
	out := make([]float32, m.dim)
	if count == 0 {
		return out
	}
	norm := 0.0
	for j := range sum {
		sum[j] /= float64(count)
		norm += sum[j] * sum[j]
	}
	norm = math.Sqrt(norm)
	if norm == 0 {
		return out
	}
	for j := range sum {
		out[j] = float32(sum[j] / norm)
	}
	return out
}

// Cosine is the similarity of two normalized vectors, 0 when either is missing.
func Cosine(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	dot := 0.0
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
	}
	return dot
}

// tokenize is BERT's uncased basic tokenizer followed by greedy
// longest-match word pieces, truncated to maxPieces.
func (m *model) tokenize(text string) []int {
	var ids []int
	for _, word := range basicWords(text) {
		ids = append(ids, m.wordPieces(word)...)
		if len(ids) >= maxPieces {
			return ids[:maxPieces]
		}
	}
	return ids
}

func (m *model) wordPieces(word string) []int {
	runes := []rune(word)
	if len(runes) > maxWordRunes {
		return []int{m.unknown}
	}
	var ids []int
	for start := 0; start < len(runes); {
		found := -1
		end := len(runes)
		for ; end > start; end-- {
			candidate := string(runes[start:end])
			if start > 0 {
				candidate = "##" + candidate
			}
			if id := m.lookup(candidate); id >= 0 {
				found = id
				break
			}
		}
		if found < 0 {
			return []int{m.unknown}
		}
		ids = append(ids, found)
		start = end
	}
	return ids
}

// basicWords cleans, lowercases, strips accents and splits text into words
// and single punctuation marks; CJK characters stand alone.
func basicWords(text string) []string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case r == 0 || r == 0xFFFD || isControl(r):
			continue
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		case isCJK(r) || isPunctuation(r):
			b.WriteRune(' ')
			b.WriteString(fold(r))
			b.WriteRune(' ')
		default:
			b.WriteString(fold(r))
		}
	}
	return strings.Fields(b.String())
}

func fold(r rune) string {
	lower := unicode.ToLower(r)
	if plain, ok := accentless[lower]; ok {
		return plain
	}
	if unicode.Is(unicode.Mn, lower) {
		return ""
	}
	return string(lower)
}

func isControl(r rune) bool {
	if r == '\t' || r == '\n' || r == '\r' {
		return false
	}
	return unicode.In(r, unicode.Cc, unicode.Cf)
}

func isPunctuation(r rune) bool {
	if r >= 33 && r <= 47 || r >= 58 && r <= 64 || r >= 91 && r <= 96 || r >= 123 && r <= 126 {
		return true
	}
	return unicode.IsPunct(r)
}

// cjkRanges are the CJK ideograph blocks BERT puts spaces around.
var cjkRanges = [][2]rune{
	{0x4E00, 0x9FFF}, {0x3400, 0x4DBF}, {0x20000, 0x2A6DF}, {0x2A700, 0x2B73F},
	{0x2B740, 0x2B81F}, {0x2B820, 0x2CEAF}, {0xF900, 0xFAFF}, {0x2F800, 0x2FA1F},
}

func isCJK(r rune) bool {
	for _, block := range cjkRanges {
		if r >= block[0] && r <= block[1] {
			return true
		}
	}
	return false
}
