package yardtui

import (
	"strconv"

	"github.com/BSH2409/hunkyard/internal/preferences"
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
func (m Model) performanceEntries(width int) (entries []listEntry, cursor int, empty []line) {
	counts := map[string]int{}
	for _, item := range m.inventory.Performance {
		counts[item.List]++
	}
	list := ""
	for i, item := range m.inventory.Performance {
		if item.List != list {
			list = item.List
			entries = append(entries, listEntry{ln: sectionHeading(performanceHeadings[list]+" · "+strconv.Itoa(counts[list]), width), index: -1})
		}
		if i == m.performanceCursor {
			cursor = len(entries)
		}
		entries = append(entries, listEntry{ln: m.performanceRow(item), index: i})
	}
	return entries, cursor, []line{plain(" Nothing needs a look."), dim(" Rules you had to say again, ignored ones and costly ones show here.")}
}

// performanceRow is what put the item in its list, then the rule or pack.
func (m Model) performanceRow(item preferences.PerformanceItem) line {
	if item.Pack != "" {
		return line{{text: padRight("pack", performanceMetricWidth), attr: ansiDim}, {text: m.packName(item.Pack)}}
	}
	rule, _ := m.rule(item.RuleID)
	metric := "rule"
	switch item.List {
	case preferences.PerformanceSaidAgain:
		metric = plural(rule.SaidAgain, "time")
	case preferences.PerformanceIgnored:
		metric = plural(ignoredEdits(rule), "edit")
	case preferences.PerformanceRarelyUseful:
		metric = plural(rule.SentTokens, "token")
	}
	return line{{text: padRight(metric, performanceMetricWidth), attr: ansiDim}, {text: collapsed(rule.Directive)}}
}

func ignoredEdits(rule preferences.InventoryRule) int {
	if rule.Graded == nil {
		return 0
	}
	return int(rule.Graded.Ignored)
}

// performanceDetail says why the selected row is listed and what the user
// can do, then shows the rule or pack as its own tab does.
func (m Model) performanceDetail(width int) []line {
	item, ok := m.selectedPerformanceItem()
	if !ok {
		return nil
	}
	rule, isRule := m.selectedRule()
	lines := append(labelled("why", performanceReason(item, rule), width), labelled("next", m.performanceAdvice(item, rule), width)...)
	lines = append(lines, nil)
	if pack, isPack := m.selectedPack(); isPack {
		return append(lines, packDetail(pack, width)...)
	}
	if !isRule {
		return nil
	}
	lines = append(lines, ruleDetail(rule, width)...)
	if rule.Graded == nil {
		lines = append(lines, labelled("graded", "not graded", width)...)
	}
	return lines
}

func performanceReason(item preferences.PerformanceItem, rule preferences.InventoryRule) string {
	switch item.List {
	case preferences.PerformanceSaidAgain:
		reason := "You said this again " + plural(rule.SaidAgain, "time") + " in 7 days"
		if rule.SaidAgainSent > 0 {
			reason += ", " + strconv.Itoa(rule.SaidAgainSent) + " of them in a session it was sent to"
		}
		return reason + "."
	case preferences.PerformanceIgnored:
		return plural(ignoredEdits(rule), "graded edit") + " broke it although the agent had it."
	case preferences.PerformanceRarelyUseful:
		return "It cost about " + plural(rule.SentTokens, "token") + " in 7 days, and few graded edits needed it."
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
		return "Reword it (e) or add an example (E)."
	case reworded:
		return "Reword it (e), add an example (E) or pin it (p)."
	}
	return "Retire it (x) if you do not need it."
}
