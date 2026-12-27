package termui

const WheelStep = 3

type ClickKind int

const (
	clickNone ClickKind = iota
	ClickKey
	ClickRow
	ClickChoice
	ClickHeader
	ClickCustom
)

type Click struct {
	Kind  ClickKind
	Key   string
	Index int
}

type Region struct {
	Row, From, To int
	Click         Click
}

type Frame struct {
	Lines   []Line
	Regions []Region
}

func NewFrame(lines []Line, width int) Frame {
	for i, ln := range lines {
		lines[i] = Clip(ln, width)
	}
	return Frame{Lines: lines, Regions: regionsOf(lines)}
}

func (f Frame) Rendered(color bool) []string {
	rendered := make([]string, len(f.Lines))
	for i, ln := range f.Lines {
		rendered[i] = Render(ln, color)
	}
	return rendered
}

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
