package termui

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// EditorLines shows the whole input wrapped beside its label, with the
// cursor block at the end; the label goes first when the field is too
// narrow for it.
func EditorLines(label, input string, width int) []Line {
	head := Span{}
	if prefix := label + ": "; TextWidth(prefix)+2 <= width {
		head = Span{Text: prefix, Attr: AttrDim}
	}
	fieldWidth := max(1, width-TextWidth(head.Text))
	texts := Wrap(input, fieldWidth)
	cursor := "█"
	if r, _ := utf8.DecodeLastRuneInString(input); len(texts) > 0 && unicode.IsSpace(r) {
		cursor = " █"
	}
	if len(texts) == 0 {
		texts = []string{""}
	}
	if last := len(texts) - 1; TextWidth(texts[last]+cursor) <= fieldWidth {
		texts[last] += cursor
	} else {
		texts = append(texts, "█")
	}
	indent := Span{Text: strings.Repeat(" ", TextWidth(head.Text))}
	lines := []Line{}
	for i, text := range texts {
		if i == 0 {
			lines = append(lines, Line{head, {Text: text}})
			continue
		}
		lines = append(lines, Line{indent, {Text: text}})
	}
	return lines
}

// A confirmation's answers, in the order the chooser shows them; No is
// selected first.
const (
	AnswerYes = iota
	AnswerNo
	AnswerCount
)

// AnswerLines is the Yes/No chooser with row selected; a click on an answer
// gives it.
func AnswerLines(selected int) []Line {
	lines := []Line{}
	for i, answer := range []KeyHint{AnswerYes: {Key: "y", Label: "Yes"}, AnswerNo: {Key: "n", Label: "No"}} {
		ln := Plain("  " + answer.Label)
		if i == selected {
			ln = Line{{Text: "▸ " + answer.Label, Attr: AttrReverse}}
		}
		lines = append(lines, Clickable(ln, Click{Kind: ClickKey, Key: answer.Key}))
	}
	return lines
}

// ChoiceRow is a row of a chooser: its text, the dim words after it, and
// whether it cannot be chosen.
type ChoiceRow struct {
	Text, Note  string
	Unavailable bool
}

// ChooserLines draws rows rows of a chooser around the selected one; a click
// on a row chooses it.
func ChooserLines(choices []ChoiceRow, selected, rows int) []Line {
	lines := []Line{}
	start := WindowStart(selected, len(choices), rows)
	for i := start; i < min(len(choices), start+rows); i++ {
		choice, note := choices[i], ""
		if choice.Note != "" {
			note = "  " + choice.Note
		}
		ln := Plain("  " + choice.Text)
		if note != "" {
			ln = append(ln, Span{Text: note, Attr: AttrDim})
		}
		if choice.Unavailable {
			ln = Dim("  " + choice.Text + note)
		}
		if i == selected {
			ln = Line{{Text: "▸ " + choice.Text + note, Attr: AttrReverse}}
		}
		lines = append(lines, Clickable(ln, Click{Kind: ClickChoice, Index: i}))
	}
	return lines
}

// EditedInput is a text field's input after key: a printable rune is added and
// backspace takes the last one away.
func EditedInput(input string, key Key) string {
	switch {
	case key.Name == "backspace":
		runes := []rune(input)
		return string(runes[:max(0, len(runes)-1)])
	case key.Name == "" && unicode.IsPrint(key.Rune):
		return input + string(key.Rune)
	}
	return input
}
