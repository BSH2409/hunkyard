package yardtui

import (
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

const (
	checkStoppedMessage = "Writing the check stopped."
	shownCheckSamples   = 3
)

// checkRefusal is why no check can be written for the selected rule. A
// pack's rule can have one: the check is the user's, not the pack's.
func checkRefusal(m Model) string {
	rule, missing := m.actionRule()
	switch {
	case missing != "":
		return missing
	case rule.Status != "active" && rule.Status != "core" || rule.IsMuted:
		return "Only a rule in use can have a check."
	case len(rule.GuardIDs) > 0:
		return "This rule already has a guard; hunkyard preferences guard list shows it."
	}
	return m.adviserProblem
}

// startCheck is C: have the model CLI write a check for rule, which waits
// for y like any proposal.
func (m Model) startCheck(rule preferences.InventoryRule) (Model, *Effect) {
	m.resolve = resolveRun{phase: resolveRunning, isCheck: true, members: []resolveMember{{id: rule.ID, text: rule.Directive}}}
	m.showMenu, m.menuCursor, m.message = false, 0, ""
	return m, &Effect{Kind: effectProposeCheck, RuleID: rule.ID}
}

// checkLines is a proposed check: what it tests, an example of each kind,
// and what it would have flagged in the history.
func checkLines(check *preferences.CheckProposal, width int) []termui.Line {
	if check == nil {
		return nil
	}
	lines := termui.Labelled("name", check.Name, width)
	for _, row := range [][2]string{
		{"files", strings.Join(check.Files, ", ")},
		{"pattern", check.Pattern},
		{"flags", check.Match[0]},
		{"allows", check.NotMatch[0]},
		{"history", checkHistory(check.Preview)},
	} {
		lines = append(lines, termui.Labelled(row[0], row[1], width)...)
	}
	if check.Preview == nil {
		return lines
	}
	for _, sample := range check.Preview.Samples[:min(len(check.Preview.Samples), shownCheckSamples)] {
		lines = append(lines, termui.Dim(termui.Truncate("  "+sample.Path+":"+strconv.Itoa(sample.Line)+"  "+sample.Text, width)))
	}
	return lines
}

func checkHistory(preview *preferences.CheckPreview) string {
	switch {
	case preview == nil:
		return "not tried: open the Yard in a repository the rule applies to"
	case preview.Commits == 0:
		return "no commit here touches these files"
	}
	return "flags " + strconv.Itoa(preview.Findings) + " of " + termui.Plural(preview.Lines, "line") + " added in the last " + termui.Plural(preview.Commits, "commit")
}
