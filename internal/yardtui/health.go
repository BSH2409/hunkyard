package yardtui

import (
	"fmt"
	"math"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// compliance sorts a rule by how often graded edits holding it followed it.
type compliance int

const (
	complianceUngraded compliance = iota
	complianceGood
	complianceWarn
	complianceAttention
)

// Below these shares a rule's row is tinted as a warning or as needing
// attention.
const (
	complianceGoodShare = 0.8
	complianceWarnShare = 0.5
)

func gradedCompliance(graded *preferences.RuleGrades) compliance {
	if graded == nil {
		return complianceUngraded
	}
	share, _, ok := graded.Compliance()
	switch {
	case !ok:
		return complianceUngraded
	case share < complianceWarnShare:
		return complianceAttention
	case share < complianceGoodShare:
		return complianceWarn
	}
	return complianceGood
}

// complianceFilters are what the compliance key cycles through; the first
// shows every rule.
var complianceFilters = []struct {
	name    string
	matches func(compliance) bool
}{
	{"all", func(compliance) bool { return true }},
	{"needs attention", func(c compliance) bool { return c == complianceWarn || c == complianceAttention }},
	{"followed", func(c compliance) bool { return c == complianceGood }},
	{"ungraded", func(c compliance) bool { return c == complianceUngraded }},
}

const (
	usefulCells    = 5
	usefulPerCell  = 2
	usefulBarWidth = usefulCells + 1
)

func usefulCount(graded *preferences.RuleGrades) float64 {
	if graded == nil {
		return 0
	}
	return graded.Useful
}

// usefulBar fills one cell for every two times the rule was useful, so a
// rule useful nine times or more fills all five.
func usefulBar(useful float64) termui.Span {
	filled := min(usefulCells, int(math.Ceil(useful/usefulPerCell)))
	bar := strings.Repeat("▮", filled) + strings.Repeat("▯", usefulCells-filled)
	if filled == 0 {
		return termui.Span{Text: bar, Attr: termui.AttrDim}
	}
	return termui.Span{Text: bar, Attr: termui.AttrBlue}
}

// rowTints are the background escapes of a row that needs a look. The
// 16 terminal colours have no soft background, so these use true colour
// where the terminal says it has it and the 256-colour palette elsewhere,
// each in a light and a dark variant.
type rowTints struct {
	warn, attention string
}

func (t rowTints) of(c compliance) string {
	switch c {
	case complianceWarn:
		return t.warn
	case complianceAttention:
		return t.attention
	}
	return ""
}

// tintsFor picks the tints from COLORTERM and COLORFGBG; a terminal that
// does not say its background is light is taken as dark.
func tintsFor(lookupEnv func(string) (string, bool)) rowTints {
	colorTerm, _ := lookupEnv("COLORTERM")
	trueColor := colorTerm == "truecolor" || colorTerm == "24bit"
	fgbg, _ := lookupEnv("COLORFGBG")
	background := fgbg[strings.LastIndex(fgbg, ";")+1:]
	light := background == "7" || background == "15"
	switch {
	case trueColor && light:
		return rowTints{warn: trueColorBackground(0xff, 0xf3, 0xcf), attention: trueColorBackground(0xff, 0xe4, 0xe6)}
	case trueColor:
		return rowTints{warn: trueColorBackground(0x3a, 0x32, 0x1c), attention: trueColorBackground(0x40, 0x22, 0x26)}
	case light:
		return rowTints{warn: "\033[48;5;230m", attention: "\033[48;5;224m"}
	}
	return rowTints{warn: "\033[48;5;58m", attention: "\033[48;5;52m"}
}

func trueColorBackground(r, g, b int) string {
	return fmt.Sprintf("\033[48;2;%d;%d;%dm", r, g, b)
}

// gradingFields are the grading lines of a rule's detail.
func gradingFields(graded *preferences.RuleGrades) []field {
	if graded == nil {
		return nil
	}
	fields := []field{}
	share, edits, ok := graded.Compliance()
	switch {
	case ok:
		attr := map[compliance]string{complianceWarn: termui.AttrYellow, complianceAttention: termui.AttrRed}[gradedCompliance(graded)]
		fields = append(fields, field{"followed", fmt.Sprintf("%.0f%% · %d of %d graded edits", share*100, int(graded.Followed), edits), attr})
	case edits > 0:
		fields = append(fields, field{"followed", termui.Plural(edits, "edit") + " graded so far, too few to judge", termui.AttrDim})
	}
	if graded.Ignored > 0 {
		fields = append(fields, field{"ignored", termui.Plural(int(graded.Ignored), "edit") + " broke it while it was in context", ""})
	}
	bar := usefulBar(graded.Useful)
	fields = append(fields, field{"useful", bar.Text + " " + termui.Plural(int(math.Round(graded.Useful)), "time"), bar.Attr})
	if notUseful := int(math.Round(graded.NotUseful)); notUseful > 0 {
		fields = append(fields, field{"unhelpful", termui.Plural(notUseful, "time"), ""})
	}
	if ok && share < complianceGoodShare {
		fields = append(fields, field{"next", "Reword it, or deliver it at the edit where it applies", ""})
	}
	for _, rank := range graded.Ranks {
		fields = append(fields, field{"base rank", fmt.Sprintf("%s %.3f", rank.Language, rank.Score), ""})
	}
	return fields
}
