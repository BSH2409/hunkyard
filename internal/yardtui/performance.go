package yardtui

import (
	"strconv"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// performanceMetricWidth fits "18500 tokens" and its gap.
const performanceMetricWidth = 14

// performanceHeadings names the performance lists.
var performanceHeadings = map[string]string{
	preferences.PerformanceSaidAgain:    "Said again",
	preferences.PerformanceIgnored:      "Ignored",
	preferences.PerformanceRarelyUseful: "Rarely useful",
	preferences.PerformanceNotSent:      "Not sent",
}

func (m Model) selectedPerformanceItem() (preferences.PerformanceItem, bool) {
	if m.performanceCursor >= len(m.inventory.Performance) {
		return preferences.PerformanceItem{}, false
	}
	return m.inventory.Performance[m.performanceCursor], true
}

// performanceItemID is what a row marks: its rule's ID or its pack's name.
func performanceItemID(item preferences.PerformanceItem) string {
	if item.Pack != "" {
		return item.Pack
	}
	return item.RuleID
}

// performanceEntries is the tab's rows, each list under a heading that
// counts it.
func (m Model) performanceEntries(width int) (entries []termui.ListEntry, cursor int, empty []termui.Line) {
	counts := map[string]int{}
	for _, item := range m.inventory.Performance {
		counts[item.List]++
	}
	list := ""
	for i, item := range m.inventory.Performance {
		if item.List != list {
			list = item.List
			entries = append(entries, termui.ListEntry{Ln: termui.SectionHeading(performanceHeadings[list]+" · "+strconv.Itoa(counts[list]), width), Index: -1})
		}
		if i == m.performanceCursor {
			cursor = len(entries)
		}
		entries = append(entries, termui.ListEntry{Ln: m.performanceRow(item), Index: i})
	}
	return entries, cursor, []termui.Line{termui.Plain(" Nothing needs a look."), termui.Dim(" Rules you had to say again, ignored ones and costly ones show here.")}
}

// performanceRow is what put the item in its list, then the rule or pack.
func (m Model) performanceRow(item preferences.PerformanceItem) termui.Line {
	if item.Pack != "" {
		return termui.Line{{Text: termui.PadRight("pack", performanceMetricWidth), Attr: termui.AttrDim}, {Text: m.packName(item.Pack)}}
	}
	rule, _ := m.rule(item.RuleID)
	metric := "rule"
	switch item.List {
	case preferences.PerformanceSaidAgain:
		metric = termui.Plural(rule.SaidAgain, "time")
	case preferences.PerformanceIgnored:
		metric = termui.Plural(ignoredEdits(rule), "edit")
	case preferences.PerformanceRarelyUseful:
		metric = termui.Plural(rule.SentTokens, "token")
	}
	return termui.Line{{Text: termui.PadRight(metric, performanceMetricWidth), Attr: termui.AttrDim}, {Text: termui.Collapsed(rule.Directive)}}
}

func ignoredEdits(rule preferences.InventoryRule) int {
	if rule.Graded == nil {
		return 0
	}
	return int(rule.Graded.Ignored)
}

// performanceDetail says why the selected row is listed and what the user
// can do, then shows the rule or pack as its own tab does.
func (m Model) performanceDetail(width int) []termui.Line {
	item, ok := m.selectedPerformanceItem()
	if !ok {
		return nil
	}
	rule, isRule := m.selectedRule()
	lines := append(termui.Labelled("why", performanceReason(item, rule), width), termui.Labelled("next", m.performanceAdvice(item, rule), width)...)
	lines = append(lines, nil)
	if pack, isPack := m.selectedPack(); isPack {
		return append(lines, packDetail(pack, width)...)
	}
	if !isRule {
		return nil
	}
	lines = append(lines, ruleDetail(rule, width)...)
	if rule.Graded == nil {
		lines = append(lines, termui.Labelled("graded", "not graded", width)...)
	}
	return lines
}

func performanceReason(item preferences.PerformanceItem, rule preferences.InventoryRule) string {
	switch item.List {
	case preferences.PerformanceSaidAgain:
		reason := "You said this again " + termui.Plural(rule.SaidAgain, "time") + " in 7 days"
		if rule.SaidAgainSent > 0 {
			reason += ", " + strconv.Itoa(rule.SaidAgainSent) + " of them in a session it was sent to"
		}
		return reason + "."
	case preferences.PerformanceIgnored:
		return termui.Plural(ignoredEdits(rule), "graded edit") + " broke it although the agent had it."
	case preferences.PerformanceRarelyUseful:
		return "It cost about " + termui.Plural(rule.SentTokens, "token") + " in 7 days, and few graded edits needed it."
	}
	if item.Pack != "" {
		return "No session received its rules in 7 days."
	}
	return "No session received it in 7 days, though others of its scope were sent."
}

// performanceAdvice names the keys that answer the reason.
func (m Model) performanceAdvice(item preferences.PerformanceItem, rule preferences.InventoryRule) string {
	reworded := item.List == preferences.PerformanceSaidAgain || item.List == preferences.PerformanceIgnored
	pack, _ := m.selectedPack()
	switch {
	case item.Pack != "" && pack.Source == "":
		return "If you do not need it, run hunkyard preferences pack remove " + item.Pack + "."
	case item.Pack != "":
		return "Turn it off (d) if you do not need it."
	case rule.Pack != "":
		return "Mute it (z) if you do not need it."
	case reworded && rule.IsPinned:
		return "Write a check for it (C), reword it (e) or add an example (E)."
	case reworded:
		return "Write a check for it (C), reword it (e), add an example (E) or pin it (p)."
	}
	return "Retire it (x) if you do not need it."
}
