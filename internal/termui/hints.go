package termui

import (
	"slices"
	"strings"
)

const (
	helpIndent  = 11
	hintGap     = "   "
	pinnedHints = 2
)

type KeyHint struct{ Key, Label string }

func HelpSection(heading string, hints []KeyHint, width int) []Line {
	lines := []Line{}
	for i, text := range packHints(hints, width-helpIndent) {
		head := Span{Text: strings.Repeat(" ", helpIndent)}
		if i == 0 {
			head = Span{Text: PadRight(" "+heading, helpIndent), Attr: AttrDim}
		}
		lines = append(lines, Line{head, {Text: text}})
	}
	return lines
}

func packHints(hints []KeyHint, width int) []string {
	lines := []string{}
	current := ""
	for _, hint := range hints {
		text := hintText(hint)
		if current != "" && TextWidth(current)+len(hintGap)+TextWidth(text) > width {
			lines, current = append(lines, current), ""
		}
		if current != "" {
			current += hintGap
		}
		current += text
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

var droppedHints = KeyHint{Key: "…"}

func hintText(hint KeyHint) string {
	if hint == droppedHints {
		return hint.Key
	}
	return KeyDisplay(hint.Key) + " " + hint.Label
}

func KeyDisplay(key string) string {
	if key == " " {
		return "space"
	}
	return key
}

func hintClick(hint KeyHint) Click {
	if hint == droppedHints || strings.ContainsAny(hint.Key, "↑↓←→") || hint.Key == "any key" {
		return Click{}
	}
	return Click{Kind: ClickKey, Key: hint.Key}
}

func Footer(message string, leading, trailing []KeyHint, width int) Line {
	room := width - 2
	if message == "" {
		left, right := fitHints(leading, trailing, room)
		return footerLine(keySpans(left, AttrBold, ""), right, width)
	}
	_, right := fitHints(nil, trailing, room-TextWidth(message)-len(hintGap))
	if len(right) > 0 {
		room -= TextWidth(joinHints(right)) + len(hintGap)
	}
	return footerLine(Plain(Truncate(message, room)), right, width)
}

func footerLine(left Line, right []KeyHint, width int) Line {
	footer := append(Line{{Text: " "}}, left...)
	if len(right) == 0 {
		return footer
	}
	gap := max(0, width-2-LineWidth(left)-TextWidth(joinHints(right)))
	if len(left) > 0 {
		gap = max(len(hintGap), gap)
	}
	return slices.Concat(footer, Line{{Text: strings.Repeat(" ", gap)}}, keySpans(right, AttrDim, AttrDim), Line{{Text: " "}})
}

func keySpans(hints []KeyHint, keyAttr, labelAttr string) Line {
	spans := Line{}
	for i, hint := range hints {
		if i > 0 {
			spans = append(spans, Span{Text: hintGap, Attr: labelAttr})
		}
		if hint == droppedHints {
			spans = append(spans, Span{Text: hint.Key, Attr: AttrDim})
			continue
		}
		spans = append(spans, Clickable(Line{{Text: KeyDisplay(hint.Key), Attr: keyAttr}, {Text: " " + hint.Label, Attr: labelAttr}}, hintClick(hint))...)
	}
	return spans
}

func fitHints(leading, trailing []KeyHint, width int) (left, right []KeyHint) {
	hints := slices.Concat(leading, trailing)
	dropOrder := []int{}
	for i := len(hints) - pinnedHints - 1; i >= len(leading); i-- {
		dropOrder = append(dropOrder, i)
	}
	for i := len(leading) - 1; i >= 0; i-- {
		dropOrder = append(dropOrder, i)
	}
	dropped := make([]bool, len(hints))
	fit := func() ([]KeyHint, []KeyHint) {
		return keptHints(leading, dropped[:len(leading)], true), keptHints(trailing, dropped[len(leading):], false)
	}
	left, right = fit()
	for _, i := range dropOrder {
		if footerWidth(left, right) <= width {
			break
		}
		dropped[i] = true
		left, right = fit()
	}
	return left, right
}

func footerWidth(left, right []KeyHint) int {
	width := TextWidth(joinHints(left)) + TextWidth(joinHints(right))
	if len(left) > 0 && len(right) > 0 {
		width += len(hintGap)
	}
	return width
}

func keptHints(hints []KeyHint, dropped []bool, marked bool) []KeyHint {
	kept := []KeyHint{}
	for i, hint := range hints {
		switch {
		case !dropped[i]:
			kept = append(kept, hint)
		case marked && (len(kept) == 0 || kept[len(kept)-1] != droppedHints):
			kept = append(kept, droppedHints)
		}
	}
	return kept
}

func joinHints(hints []KeyHint) string {
	parts := []string{}
	for _, hint := range hints {
		parts = append(parts, hintText(hint))
	}
	return strings.Join(parts, hintGap)
}
