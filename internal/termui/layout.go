package termui

import (
	"slices"
	"strings"
)

// SectionHeading is HeadingLine with its text bold.
func SectionHeading(text string, width int) Line {
	rule := strings.Repeat("─", max(0, width-TextWidth(text)-4))
	return Line{{Text: "── ", Attr: AttrDim}, {Text: text, Attr: AttrBold}, {Text: " " + rule, Attr: AttrDim}}
}

// HeadingLine is "── text ───" across width cells.
func HeadingLine(text string, width int) Line {
	label := "── " + text + " "
	return Dim(label + strings.Repeat("─", max(0, width-TextWidth(label))))
}

const (
	SideBySideWidth = 100
	areaMinRows     = 3
	LabelWidth      = 10
)

// Layout places the regions: the list on the left (or on top) and the
// detail area, which holds the selected item's detail or the open form.
type Layout struct {
	Side                 bool
	ListWidth, AreaWidth int
	Rules                bool
	ListRows, AreaRows   int // AreaRows is 0 beside the list and when the stacked detail is dropped
}

func NewLayout(width int) Layout {
	if width < SideBySideWidth {
		return Layout{ListWidth: width, AreaWidth: max(1, width-1)}
	}
	listWidth := (width - 1) / 2
	return Layout{Side: true, ListWidth: listWidth, AreaWidth: width - listWidth - 2}
}

// Allocate shares rest rows between the list, the rule lines and the
// stacked detail. Short of rows it drops the detail first, then the rule
// lines; an area that needs rows (an open form, the menu, the resolve view)
// keeps them before both, leaving the list at least keep rows when it can.
func (l Layout) Allocate(rest, listLength, areaLength, need, keep int) Layout {
	l.ListRows = min(1, rest)
	rest -= l.ListRows
	claimArea := func(rows int) {
		if !l.Side && l.AreaRows == 0 && rows > 0 && rest > rows {
			l.AreaRows, rest = rows, rest-rows-1
		}
	}
	if need > 0 {
		if !l.Side && rest < 2 {
			l.AreaRows, l.ListRows = rest+l.ListRows, 0
			return l
		}
		claimArea(min(need, areaMinRows, rest-1))
	}
	if rest >= 2 {
		l.Rules, rest = true, rest-2
	}
	claimArea(min(areaLength, areaMinRows))
	if l.AreaRows == 0 {
		l.ListRows += rest
		return l
	}
	total := l.ListRows + l.AreaRows + rest
	want := max(min(areaLength, total/2), need)
	l.AreaRows = max(1, min(total-keep, max(l.AreaRows, total-listLength, want)))
	l.ListRows = total - l.AreaRows
	return l
}

// Body is the list and what area draws beside it, or under it.
func (l Layout) Body(width int, list []Line, areaLines func(width, rows int) []Line) []Line {
	body := []Line{}
	if l.Side {
		area := areaLines(l.AreaWidth, l.ListRows)
		for i := range l.ListRows {
			body = append(body, slices.Concat(Pad(lineAt(list, i), l.ListWidth), Dim("│"), margined(lineAt(area, i))))
		}
		return body
	}
	body = append(body, list[:min(len(list), l.ListRows)]...)
	for len(body) < l.ListRows {
		body = append(body, nil)
	}
	if l.AreaRows == 0 {
		return body
	}
	if l.ListRows > 0 {
		body = append(body, Dim(labelledRule(width, "")))
	}
	area := areaLines(l.AreaWidth, l.AreaRows)
	for i := range l.AreaRows {
		body = append(body, margined(lineAt(area, i)))
	}
	return body
}

// Tab is a tab's name, the key that opens it and the count it shows.
type Tab struct{ Key, Name, Count string }

// TabsLine is title and the tabs, the current one reversed. A click on a
// tab presses its key, unless the tabs are locked.
func TabsLine(title string, tabs []Tab, current int, locked bool) Line {
	ln := Line{}
	if title != "" {
		ln = Line{{Text: " " + title + " "}}
	}
	for i, t := range tabs {
		label := Span{Text: " " + strings.TrimSpace(t.Name+" "+t.Count) + " "}
		if i == current {
			label.Attr = AttrBold + AttrReverse
		}
		if !locked {
			label.Click = Click{Kind: ClickKey, Key: t.Key}
		}
		ln = append(ln, Span{Text: " "}, label)
	}
	return ln
}

// HeaderLine is the tabs and, right-aligned, the summary, which is left out
// whole when it does not fit.
func HeaderLine(tabs, summary Line, width int) Line {
	gap := width - LineWidth(tabs) - LineWidth(summary) - 1
	if LineWidth(summary) == 0 || gap < 3 {
		return tabs
	}
	return slices.Concat(tabs, Line{{Text: strings.Repeat(" ", gap)}}, summary, Line{{Text: " "}})
}

func (l Layout) RuleLine(width int, joint, label string) Line {
	if !l.Side {
		return Dim(labelledRule(width, label))
	}
	return Dim(labelledRule(l.ListWidth, label) + joint + strings.Repeat("─", width-l.ListWidth-1))
}

func labelledRule(width int, label string) string {
	if label == "" || TextWidth(label)+3 > width {
		return strings.Repeat("─", width)
	}
	return strings.Repeat("─", width-TextWidth(label)-3) + " " + label + " ─"
}

func Labelled(label, value string, width int) []Line {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	lines := []Line{}
	indent := LabelWidth
	head := Span{Text: PadRight(label, indent), Attr: AttrDim}
	if width <= indent+2 {
		lines = append(lines, Line{{Text: label, Attr: AttrDim}, {}})
		head, indent = Span{}, 0
	}
	continuation := Span{Text: strings.Repeat(" ", indent)}
	for _, part := range Wrap(value, width-indent) {
		lines = append(lines, Line{head, {Text: part}})
		head = continuation
	}
	return lines
}
