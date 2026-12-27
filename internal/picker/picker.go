package picker

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

const (
	ansiDim     = "\033[2m"
	ansiReverse = "\033[7m"
	ansiReset   = "\033[0m"
	hideCursor  = "\033[?25l"
	showCursor  = "\033[?25h"

	maxVisible = 12

	rowOverhead = 5
)

// Rows wider than the terminal wrap onto a second physical line, which would
// desync the cursor arithmetic in render and erase, so every line is truncated
// to fit.
type screen struct {
	columns int
	rows    int
}

var fallbackScreen = screen{columns: 80, rows: 24}

func (s screen) visibleRows() int {
	available := s.rows - 2
	if available < 1 {
		return 1
	}
	if available > maxVisible {
		return maxVisible
	}
	return available
}

var ErrCancelled = errors.New("selection cancelled")

type Item struct {
	Label  string
	Detail string
	Note   string
}

func (i Item) disabled() bool { return i.Note != "" }

func Select(in *os.File, out io.Writer, prompt string, items []Item) (int, error) {
	if len(items) == 0 {
		return 0, errors.New("no items to choose from")
	}
	state, err := term.MakeRaw(int(in.Fd()))
	if err != nil {
		return 0, fmt.Errorf("entering raw mode: %w", err)
	}
	defer func() {
		_ = term.Restore(int(in.Fd()), state)
		fmt.Fprint(out, showCursor)
	}()
	fmt.Fprint(out, hideCursor)
	return run(in, out, prompt, items, terminalScreen(in))
}

func terminalScreen(in *os.File) screen {
	columns, rows, err := term.GetSize(int(in.Fd()))
	if err != nil || columns <= 0 || rows <= 0 {
		return fallbackScreen
	}
	return screen{columns: columns, rows: rows}
}

func run(in io.Reader, out io.Writer, prompt string, items []Item, s screen) (int, error) {
	l := &list{items: items, screen: s}
	l.cursor = l.firstSelectable()
	reader := bufio.NewReader(in)

	drawn := 0
	for {
		drawn = l.render(out, prompt, drawn)
		key, err := readKey(reader)
		if err != nil {
			erase(out, drawn)
			return 0, err
		}
		switch key {
		case keyUp:
			l.move(-1)
		case keyDown:
			l.move(1)
		case keyCancel:
			erase(out, drawn)
			return 0, ErrCancelled
		case keyEnter:
			if !l.items[l.cursor].disabled() {
				erase(out, drawn)
				return l.cursor, nil
			}
		}
	}
}

func erase(out io.Writer, drawn int) {
	if drawn == 0 {
		return
	}
	fmt.Fprintf(out, "\033[%dA\r\033[J", drawn)
}

type list struct {
	items  []Item
	screen screen
	cursor int
	offset int
}

func (l *list) firstSelectable() int {
	for i, item := range l.items {
		if !item.disabled() {
			return i
		}
	}
	return 0
}

func (l *list) move(delta int) {
	for i := l.cursor + delta; i >= 0 && i < len(l.items); i += delta {
		if !l.items[i].disabled() {
			l.cursor = i
			return
		}
	}
}

func (l *list) window() (start, end int) {
	visible := l.screen.visibleRows()
	if len(l.items) <= visible {
		return 0, len(l.items)
	}
	if l.cursor < l.offset {
		l.offset = l.cursor
	}
	if l.cursor >= l.offset+visible {
		l.offset = l.cursor - visible + 1
	}
	return l.offset, l.offset + visible
}

func (l *list) render(out io.Writer, prompt string, drawn int) int {
	var b strings.Builder
	if drawn > 0 {
		fmt.Fprintf(&b, "\033[%dA", drawn)
	}

	writeLine(&b, Truncate(prompt, l.screen.columns))
	lines := 1

	start, end := l.window()
	width := min(labelWidth(l.items[start:end]), l.screen.columns/2)
	for i := start; i < end; i++ {
		writeLine(&b, l.row(i, width))
		lines++
	}

	footer := "↑/↓ move · enter resume · q cancel"
	if end-start < len(l.items) {
		footer = fmt.Sprintf("%s · showing %d-%d of %d", footer, start+1, end, len(l.items))
	}
	writeLine(&b, ansiDim+Truncate(footer, l.screen.columns)+ansiReset)
	lines++

	fmt.Fprint(out, b.String())
	return lines
}

func (l *list) row(i, width int) string {
	item := l.items[i]
	label := Truncate(item.Label, width)
	label += strings.Repeat(" ", width-utf8.RuneCountInString(label))
	trailing := item.Detail
	if item.disabled() {
		trailing = item.Note
	}

	// Truncate the plain text before adding escapes, so the visible width is
	// what gets measured and the ANSI codes stay intact.
	text := Truncate(fmt.Sprintf("%s  %s", label, trailing), l.screen.columns-rowOverhead)
	switch {
	case item.disabled():
		return "    " + ansiDim + text + ansiReset
	case i == l.cursor:
		return "  " + ansiReverse + "❯ " + text + " " + ansiReset
	default:
		return "    " + text
	}
}

func Truncate(text string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	runes := []rune(text)
	if max == 1 {
		return "…"
	}
	return strings.TrimRight(string(runes[:max-1]), " ") + "…"
}

// Erases the current line before writing, so a shorter row cannot leave
// characters behind from the previous frame.
func writeLine(b *strings.Builder, text string) {
	b.WriteString("\r\033[K")
	b.WriteString(text)
	b.WriteString("\r\n")
}

func labelWidth(items []Item) int {
	width := 0
	for _, item := range items {
		if n := utf8.RuneCountInString(item.Label); n > width {
			width = n
		}
	}
	return width
}

type key int

const (
	keyNone key = iota
	keyUp
	keyDown
	keyEnter
	keyCancel
)

func readKey(r *bufio.Reader) (key, error) {
	c, err := r.ReadByte()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return keyNone, ErrCancelled
		}
		return keyNone, err
	}
	return classifyKey(c, r)
}

func classifyKey(c byte, r *bufio.Reader) (key, error) {
	switch c {
	case '\r', '\n':
		return keyEnter, nil
	case 'k':
		return keyUp, nil
	case 'j':
		return keyDown, nil
	case 'q', 3, 4:
		return keyCancel, nil
	case 27:
		return readEscape(r)
	}
	return keyNone, nil
}

// A tty read returns as soon as one byte is available, so the three bytes
// of an arrow key can arrive in separate reads over SSH or a loaded pty —
// deciding what ESC meant by what is already buffered would turn an arrow into
// a stray keypress. A bare ESC is not a cancel (q and Ctrl-C are), so whatever
// the user types next is simply handled as its own key.
func readEscape(r *bufio.Reader) (key, error) {
	c, err := r.ReadByte()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return keyNone, ErrCancelled
		}
		return keyNone, err
	}
	if c != '[' {
		return classifyKey(c, r)
	}

	c, err = r.ReadByte()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return keyNone, ErrCancelled
		}
		return keyNone, err
	}
	switch c {
	case 'A':
		return keyUp, nil
	case 'B':
		return keyDown, nil
	}
	return keyNone, nil
}
