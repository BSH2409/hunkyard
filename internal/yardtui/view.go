package yardtui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

const (
	statusWidth = 10
	maxExamples = 2
	// The resolve view leaves the cursor row and one row on each side, so its
	// title and decision fit a short screen.
	menuListRows    = 5
	resolveListRows = 3
)

type field struct{ label, value, attr string }

var statusAttrs = map[string]string{
	"core":       termui.AttrBold + termui.AttrMagenta,
	"active":     termui.AttrGreen,
	"candidate":  termui.AttrYellow,
	"dormant":    termui.AttrDim + termui.AttrYellow,
	"conflicted": termui.AttrRed,
	"retired":    termui.AttrDim,
	"merged":     termui.AttrDim,
}

var headerTabs = [tabCount]termui.Tab{tabToday: {Key: "0", Name: "Today"}, tabSuggestions: {Key: "1", Name: "Suggestions"}, tabRules: {Key: "2", Name: "Rules"}, tabPacks: {Key: "3", Name: "Packs"}, tabPerformance: {Key: "4", Name: "Performance"}}

func (m Model) tabsLine(hasTitle, hasCounts bool) termui.Line {
	title, tabs := "", slices.Clone(headerTabs[:])
	if hasTitle {
		title = "Hunkyard"
	}
	if hasCounts {
		tabs[tabSuggestions].Count = strconv.Itoa(len(m.inventory.Suggestions))
		tabs[tabRules].Count = strconv.Itoa(m.liveRuleCount())
		tabs[tabPacks].Count = strconv.Itoa(len(m.inventory.Packs))
		tabs[tabPerformance].Count = strconv.Itoa(len(m.inventory.Performance))
	}
	return termui.TabsLine(title, tabs, int(m.tab), m.form.kind != "")
}

func (m Model) header(width int) termui.Line {
	tabs, summary := termui.Line{}, termui.Line{}
	for _, form := range []struct{ hasTitle, hasCounts bool }{{true, true}, {false, true}, {false, false}} {
		tabs = m.tabsLine(form.hasTitle, form.hasCounts)
		summary = m.headerSummary(width - termui.LineWidth(tabs) - 4)
		if termui.LineWidth(tabs) <= width && setFilters(summary) == setFilters(m.headerSummary(width)) {
			break
		}
	}
	return termui.HeaderLine(tabs, summary, width)
}

func (m Model) headerSummary(room int) termui.Line {
	switch m.tab {
	case tabSuggestions:
		return termui.Line{{Text: m.suggestionSummary(), Attr: termui.AttrDim}}
	case tabRules:
		return m.filterSummary(room)
	case tabPerformance:
		return termui.Dim("last 7 days")
	}
	return nil
}

func setFilters(summary termui.Line) int {
	set := 0
	for _, part := range summary {
		if part.Attr == termui.AttrBold {
			set++
		}
	}
	return set
}

func (m Model) filterSummary(room int) termui.Line {
	visible, total := len(m.visibleRules()), m.filterableRuleCount()
	parts := []termui.Span{
		{Text: fmt.Sprintf("%d of %d", visible, total), Attr: termui.AttrDim},
		m.filterSpan("status "+statusFilters[m.statusFilter].name, m.statusFilter != 0, "t"),
		m.filterSpan("scope "+cmp.Or(repoShortName(m.scopeFilter), "all"), m.scopeFilter != "", "o"),
		m.filterSpan("surface "+cmp.Or(m.surfaceFilter, "all"), m.surfaceFilter != "", "f"),
		m.filterSpan(fmt.Sprintf("%q", m.search), true, "/"),
		m.filterSpan("pack "+m.packName(m.packFilter), true, "b"),
		m.filterSpan("layer "+layerName(m.layerFilter), true, "L"),
		m.filterSpan("compliance "+complianceFilters[m.compliance].name, true, "C"),
		m.filterSpan("sort useful", true, "U"),
	}
	if visible == total {
		parts[0].Text = ""
	}
	if m.search == "" {
		parts[4].Text = ""
	}
	if m.packFilter == "" {
		parts[5].Text = ""
	}
	if m.layerFilter == "" {
		parts[6].Text = ""
	}
	if m.compliance == 0 {
		parts[7].Text = ""
	}
	if !m.byUseful {
		parts[8].Text = ""
	}
	joined := func() termui.Line {
		summary := termui.Line{}
		for _, part := range parts {
			if part.Text == "" {
				continue
			}
			if len(summary) > 0 {
				summary = append(summary, termui.Span{Text: " · ", Attr: termui.AttrDim})
			}
			summary = append(summary, part)
		}
		return summary
	}
	dropOrder := []int{0, 3, 8, 6, 5, 7, 1, 2, 4}
	atDefault := func(i int) bool { return parts[i].Attr == termui.AttrDim }
	dropOrder = slices.Concat(
		slices.DeleteFunc(slices.Clone(dropOrder), func(i int) bool { return !atDefault(i) }),
		slices.DeleteFunc(slices.Clone(dropOrder), atDefault),
	)
	for _, drop := range dropOrder {
		if termui.LineWidth(joined()) <= room {
			break
		}
		parts[drop].Text = ""
	}
	return joined()
}

func (m Model) filterSpan(text string, set bool, key string) termui.Span {
	s := termui.Span{Text: text, Attr: termui.AttrDim}
	if set {
		s.Attr = termui.AttrBold
	}
	if m.form.kind == "" {
		s.Click = termui.Click{Kind: termui.ClickKey, Key: key}
	}
	return s
}

func (m Model) liveRuleCount() int {
	count := 0
	for _, rule := range m.inventory.Rules {
		if isLive(rule) {
			count++
		}
	}
	return count
}

func (m Model) filterableRuleCount() int {
	count := 0
	for _, rule := range m.inventory.Rules {
		if isLive(rule) || statusFilters[m.statusFilter].matches(m, rule) {
			count++
		}
	}
	return count
}

func (m Model) activeFilters() []string {
	active := []string{}
	if m.statusFilter != 0 {
		active = append(active, "status "+statusFilters[m.statusFilter].name)
	}
	if m.scopeFilter != "" {
		active = append(active, "scope "+repoShortName(m.scopeFilter))
	}
	if m.surfaceFilter != "" {
		active = append(active, "surface "+m.surfaceFilter)
	}
	if m.packFilter != "" {
		active = append(active, "pack "+m.packName(m.packFilter))
	}
	if m.layerFilter != "" {
		active = append(active, "layer "+layerName(m.layerFilter))
	}
	if m.compliance != 0 {
		active = append(active, "compliance "+complianceFilters[m.compliance].name)
	}
	if m.search != "" {
		active = append(active, fmt.Sprintf("search %q", m.search))
	}
	return active
}

func (m Model) listEntries(width int) (entries []termui.ListEntry, cursor int, empty []termui.Line) {
	switch m.tab {
	case tabToday:
		return m.todayEntries(width)
	case tabPerformance:
		return m.performanceEntries(width)
	case tabSuggestions:
		for i, suggestion := range m.inventory.Suggestions {
			entries = append(entries, termui.ListEntry{Ln: m.suggestionRow(suggestion), Index: i})
		}
		return entries, m.suggestionCursor, []termui.Line{termui.Plain(" No suggestions."), termui.Dim(" 2 browses the rules.")}
	case tabPacks:
		if len(m.inventory.Packs) > 0 {
			heading, rows := packTable(m.inventory.Packs)
			entries = append(entries, termui.ListEntry{Ln: heading, Index: -1})
			for i, row := range rows {
				entries = append(entries, termui.ListEntry{Ln: row, Index: i})
			}
		}
		return entries, m.packCursor + 1, []termui.Line{termui.Plain(" No packs installed."), termui.Dim(" Install one with: hunkyard preferences pack install SOURCE")}
	}
	visible := m.visibleRules()
	for i, rule := range visible {
		if i == 0 || scopeOf(rule) != scopeOf(visible[i-1]) {
			entries = append(entries, termui.ListEntry{Ln: groupHeader(visible[i:], width), Index: -1})
		}
		if i == m.ruleCursor {
			cursor = len(entries)
		}
		status := statusTag(rule)
		directive := termui.Span{Text: termui.Collapsed(rule.Directive)}
		if !isLive(rule) {
			directive.Attr = termui.AttrDim
		}
		entries = append(entries, termui.ListEntry{Ln: termui.Line{
			{Text: status, Attr: statusAttrs[status]},
			{Text: strings.Repeat(" ", max(1, statusWidth+1-termui.TextWidth(status)))},
			usefulBar(usefulCount(rule.Graded)),
			{Text: " "},
			directive,
		}, Index: i})
	}
	if len(m.inventory.Rules) == 0 {
		return entries, cursor, []termui.Line{termui.Dim(" No rules yet")}
	}
	filters := m.activeFilters()
	if len(filters) == 0 {
		filters = []string{"status " + statusFilters[m.statusFilter].name}
	}
	return entries, cursor, filteredOut(filters, width)
}

func groupHeader(rules []preferences.InventoryRule, width int) termui.Line {
	count := 0
	for count < len(rules) && scopeOf(rules[count]) == scopeOf(rules[0]) {
		count++
	}
	return termui.HeadingLine(scopeName(scopeOf(rules[0]))+" · "+strconv.Itoa(count), width)
}

func filteredOut(filters []string, width int) []termui.Line {
	what := " No rules match " + strings.Join(filters, ", ") + ";"
	how := " t, o, f, b, L or / change the filters."
	if termui.TextWidth(what+how) <= width {
		return []termui.Line{{{Text: what}, {Text: how, Attr: termui.AttrDim}}}
	}
	lines := []termui.Line{}
	for _, text := range termui.Wrap(what, max(1, width-1)) {
		lines = append(lines, termui.Plain(" "+text))
	}
	for _, text := range termui.Wrap(how, max(1, width-1)) {
		lines = append(lines, termui.Dim(" "+text))
	}
	return lines
}

func statusTag(rule preferences.InventoryRule) string {
	switch {
	case rule.Status != "superseded":
		return rule.Status
	case rule.SupersededBy != "":
		return "merged"
	}
	return "retired"
}

func scopeName(s scope) string {
	if s.kind == "global" {
		return "global"
	}
	return repoShortName(s.repoKey)
}

func repoShortName(repoKey string) string {
	name, digest := repoKey, ""
	if i := strings.LastIndex(repoKey, "-"); i >= 0 {
		name, digest = repoKey[:i], repoKey[i+1:]
	}
	if len(digest) != 12 || strings.Trim(digest, "0123456789abcdef") != "" {
		return repoKey
	}
	return name
}

func (m Model) listArea(entries []termui.ListEntry, cursor int, empty []termui.Line, width, rows int) []termui.Line {
	switch {
	case m.showHelp:
		return helpLines(width, m.inventory.GenerationID, m.adviserLabel, m.polishAdviserLabel, m.maintenanceLabel, m.autoPolishLabel, m.autoPolishTip)
	case len(entries) == 0:
		return empty
	}
	ids := m.rowIDs()
	tints := map[int]string{}
	if m.tab == tabRules {
		for i, rule := range m.visibleRules() {
			tints[i] = m.tints.of(gradedCompliance(rule.Graded))
		}
	}
	return termui.ListWindow(entries, cursor, width, rows, m.form.kind != "", func(entry termui.ListEntry, selected bool) termui.Line {
		return m.listRow(entry, selected, m.isMarked(ids[entry.Index]), tints[entry.Index], width)
	})
}

// listRow is an item's row on tint, or on the terminal's background when
// tint is empty.
func (m Model) listRow(entry termui.ListEntry, isSelected, isMarked bool, tint string, width int) termui.Line {
	cursorCell, marker := termui.Span{Text: "  "}, termui.Span{Text: "  "}
	if isSelected {
		cursorCell.Text = "❯ "
	}
	if isMarked {
		marker.Text = markGlyph + " "
	}
	target, markTarget := termui.Click{Kind: termui.ClickRow, Index: entry.Index}, termui.Click{Kind: clickMark, Index: entry.Index}
	switch {
	case m.form.kind != "":
		target, markTarget = termui.Click{}, termui.Click{}
	case m.tab == tabPacks || m.tab == tabToday:
		markTarget = target
	}
	row := termui.Pad(slices.Concat(termui.Clickable(termui.Line{cursorCell}, target), termui.Clickable(termui.Line{marker}, markTarget), termui.Clickable(entry.Ln, target)), width)
	row[len(row)-1].Click = target
	switch {
	case isSelected:
		return termui.Styled(row, termui.AttrReverse)
	case tint != "":
		return termui.Styled(row, tint)
	}
	return row
}

const markGlyph = "*"

func (m Model) areaLines(width, rows int) []termui.Line {
	switch {
	case m.form.kind != "":
		return m.formLines(width, rows)
	case m.resolve.showing():
		return m.resolveLines(width, rows)
	case m.showMenu:
		return m.menuArea(width, rows)
	}
	return m.detailLines(width)
}

func (m Model) detailLines(width int) []termui.Line {
	switch m.tab {
	case tabToday:
		return m.todayDetail(width)
	case tabPerformance:
		return m.performanceDetail(width)
	case tabRules:
		if rule, ok := m.selectedRule(); ok {
			return ruleDetail(rule, width)
		}
		return nil
	case tabPacks:
		if pack, ok := m.selectedPack(); ok {
			return packDetail(pack, width)
		}
		return nil
	}
	if suggestion, ok := m.selectedSuggestion(); ok {
		return m.suggestionDetail(suggestion, width)
	}
	return nil
}

func ruleDetail(rule preferences.InventoryRule, width int) []termui.Line {
	scope := "global"
	if rule.ScopeKind == "repository" {
		scope = "repository · " + repoShortName(rule.RepoKey)
	}
	load := slices.Clone(rule.Surfaces)
	if rule.IsPinned {
		load = append(load, "always")
	}
	seen := termui.Plural(rule.Observations, "time") + " · " + termui.Plural(rule.Sessions, "session")
	if rule.Explicit > 0 {
		seen += " · " + strconv.Itoa(rule.Explicit) + " explicit"
	}
	status := []string{statusTag(rule)}
	if rule.IsAccepted {
		status = append(status, "accepted")
	}
	if !rule.IsEditable {
		status = append(status, cmp.Or(rule.PackTitle, "imported"))
	}
	if rule.IsMuted {
		status = append(status, "muted")
	}
	fields := []field{{"scope", scope, ""}, {"load", cmp.Or(strings.Join(load, ", "), "none"), ""}, {"seen", seen, ""}, {"sent", sentSummary(rule), ""}, {"status", strings.Join(status, ", "), statusAttrs[statusTag(rule)]}}
	if len(rule.GuardIDs) > 0 {
		fields = append(fields, field{"guards", strconv.Itoa(len(rule.GuardIDs)), ""})
	}
	fields = append(fields, gradingFields(rule.Graded)...)
	if len(rule.ConflictsWith) > 0 {
		fields = append(fields, field{"conflicts", strconv.Itoa(len(rule.ConflictsWith)), ""})
	}
	if rule.Layer != "" {
		fields = append(fields, field{"layer", layerName(rule.Layer), ""})
	}
	if reason := rule.NotDelivered; reason != "" {
		fields = append(fields, field{"not sent", cmp.Or(notDeliveredText[reason], reason), termui.AttrYellow})
	}
	lines := append(termui.PlainLines(termui.Wrap(rule.Directive, width)), exampleLines(rule.Example, width)...)
	lines = append(lines, nil)
	// What the developer said is evidence for the rule, not its example.
	for _, example := range rule.Examples[:min(len(rule.Examples), maxExamples)] {
		fields = append(fields, field{"said", example, ""})
	}
	for _, f := range fields {
		for _, ln := range termui.Labelled(f.label, f.value, width) {
			ln[1].Attr = f.attr
			lines = append(lines, ln)
		}
	}
	return lines
}

func sentSummary(rule preferences.InventoryRule) string {
	if rule.SentSessions == 0 {
		return ""
	}
	return termui.Plural(rule.SentSessions, "session") + " in 7 days · about " + termui.Plural(rule.SentTokens, "token")
}
