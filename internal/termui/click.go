package termui

// WheelStep is how many rows one notch of the wheel moves the selection.
const WheelStep = 3

type ClickKind int

const (
	clickNone   ClickKind = iota
	ClickKey              // press key
	ClickRow              // select list row index; on the selected row, act on it
	ClickChoice           // choose (or toggle) row index of the form's chooser or checklist
	ClickHeader           // a group header of the list: the wheel scrolls over it, a click does nothing
	ClickCustom           // the first kind a screen may define for itself
)

// Click is what a click on a span means.
type Click struct {
	Kind  ClickKind
	Key   string
	Index int
}

// Region is a run of cells [from, to) on row where a click means click.
type Region struct {
	Row, From, To int
	Click         Click
}

// Frame is one screen: its lines and where they can be clicked.
type Frame struct {
	Lines   []Line
	Regions []Region
}

// NewFrame clips every line to width and reads the regions off its spans,
// so a click lands where the text it stands for is drawn.
func NewFrame(lines []Line, width int) Frame {
	for i, ln := range lines {
		lines[i] = Clip(ln, width)
	}
	return Frame{Lines: lines, Regions: regionsOf(lines)}
}

// Rendered is the frame's lines as the terminal takes them.
func (f Frame) Rendered(color bool) []string {
	rendered := make([]string, len(f.Lines))
	for i, ln := range f.Lines {
		rendered[i] = Render(ln, color)
	}
	return rendered
}

// regionsOf measures each line's clickable spans, joining neighbours that
// mean the same click.
func regionsOf(lines []Line) []Region {
	regions := []Region{}
	for row, ln := range lines {
		column := 0
		for _, s := range ln {
			width := TextWidth(s.Text)
			last := len(regions) - 1
			switch {
			case s.Click.Kind == clickNone || width == 0:
			case last >= 0 && regions[last].Row == row && regions[last].To == column && regions[last].Click == s.Click:
				regions[last].To += width
			default:
				regions = append(regions, Region{Row: row, From: column, To: column + width, Click: s.Click})
			}
			column += width
		}
	}
	return regions
}

func (f Frame) At(x, y int) (Click, bool) {
	for _, r := range f.Regions {
		if r.Row == y && r.From <= x && x < r.To {
			return r.Click, true
		}
	}
	return Click{}, false
}
