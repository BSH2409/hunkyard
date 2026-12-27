package yardtui

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

type ReviewState string

const (
	ReviewWaiting      ReviewState = "waiting for you"
	ReviewAgentWorking ReviewState = "agent working"
	ReviewUnreachable  ReviewState = "not answering"
	ReviewPaused       ReviewState = "paused"
)

type Review struct {
	Key          string
	Title        string
	Repository   string
	Branch       string
	Folder       string
	State        ReviewState
	Round        int
	OpenComments int
	URL          string
	LastActivity time.Time
}

const (
	todaySuggestions = "suggestions"
	todayLearned     = "learned"
)

const learnedDays = 7

const (
	ageWidth  = 4
	openWidth = 8
)

type todayGroup struct {
	heading string
	rows    []todayRow
}

type todayRow struct {
	id     string
	review Review
}

func (m Model) todayGroups() []todayGroup {
	waiting := todayGroup{"Waiting for you", m.reviewsIn(ReviewWaiting)}
	if len(m.inventory.Suggestions) > 0 {
		waiting.rows = append(waiting.rows, todayRow{id: todaySuggestions})
	}
	learned := todayGroup{heading: "Learned in " + strconv.Itoa(learnedDays) + " days"}
	if len(m.learnedRules()) > 0 {
		learned.rows = []todayRow{{id: todayLearned}}
	}
	groups := []todayGroup{
		waiting,
		{"Agent working", m.reviewsIn(ReviewAgentWorking)},
		{"Not answering", m.reviewsIn(ReviewUnreachable)},
		{"Paused", m.reviewsIn(ReviewPaused)},
		learned,
	}
	return slices.DeleteFunc(groups, func(g todayGroup) bool { return len(g.rows) == 0 })
}

func (m Model) reviewsIn(state ReviewState) []todayRow {
	rows := []todayRow{}
	for _, review := range m.reviews {
		if review.State == state {
			rows = append(rows, todayRow{id: review.Key, review: review})
		}
	}
	return rows
}

func (m Model) todayRows() []todayRow {
	rows := []todayRow{}
	for _, group := range m.todayGroups() {
		rows = append(rows, group.rows...)
	}
	return rows
}

func (m Model) selectedTodayRow() (todayRow, bool) {
	rows := m.todayRows()
	if m.todayCursor >= len(rows) {
		return todayRow{}, false
	}
	return rows[m.todayCursor], true
}

func (m Model) learnedRules() []preferences.InventoryRule {
	learned := slices.DeleteFunc(slices.Clone(m.inventory.Rules), func(rule preferences.InventoryRule) bool { return !m.isLearned(rule) })
	slices.SortStableFunc(learned, func(a, b preferences.InventoryRule) int { return createdAt(b).Compare(createdAt(a)) })
	return learned
}

func (m Model) isLearned(rule preferences.InventoryRule) bool {
	created := createdAt(rule)
	return isLive(rule) && rule.IsEditable && !created.IsZero() && created.After(m.now.AddDate(0, 0, -learnedDays))
}

func createdAt(rule preferences.InventoryRule) time.Time {
	created, _ := time.Parse(time.RFC3339, rule.CreatedAt)
	return created
}

func (m Model) ReviewsListed(reviews []Review, err error, now time.Time) Model {
	selected, _ := m.selectedTodayRow()
	first := !m.reviewsListed && m.todayCursor == 0
	m.now, m.reviewsListed, m.reviewsProblem = now, true, ""
	if err != nil {
		m.reviewsProblem = err.Error()
	} else {
		m.reviews = reviews
	}
	if first {
		return m
	}
	return m.withTodayRow(selected.id)
}

func (m Model) withTodayRow(id string) Model {
	rows := m.todayRows()
	if index := slices.IndexFunc(rows, func(row todayRow) bool { return row.id == id }); index >= 0 {
		m.todayCursor = index
	}
	m.todayCursor = termui.Clamped(m.todayCursor, len(rows))
	return m
}

func (m Model) openTodayRow() (Model, *Effect) {
	row, ok := m.selectedTodayRow()
	switch {
	case !ok:
		return m, nil
	case row.id == todaySuggestions:
		m.tab = tabSuggestions
		return m, nil
	case row.id == todayLearned:
		m.tab, m.ruleCursor = tabRules, 0
		m.statusFilter = slices.IndexFunc(statusFilters, func(f statusFilter) bool { return f.name == newStatus })
		m.scopeFilter, m.surfaceFilter, m.packFilter, m.layerFilter, m.search = "", "", "", "", ""
		return m, nil
	case m.opening != "":
		return m, nil
	}
	m.opening = "Opening " + row.review.Title + "…"
	if row.review.State == ReviewPaused {
		m.opening = "Resuming " + row.review.Title + "…"
	}
	return m, &Effect{Kind: effectOpenReview, Review: row.review}
}

func (m Model) ReviewOpened(url string, err error) Model {
	m.opening = ""
	switch {
	case err == nil:
		m.message = "Opened " + url
	case url != "":
		m.message = "Open " + url + " in your browser."
	default:
		m.message = err.Error()
	}
	return m
}

func (m Model) todayEnterHint() (termui.KeyHint, bool) {
	row, ok := m.selectedTodayRow()
	label := "open"
	switch {
	case row.id == todaySuggestions:
		label = "decide"
	case row.id == todayLearned:
		label = "show"
	case row.review.State == ReviewPaused:
		label = "resume"
	}
	return termui.KeyHint{Key: "enter", Label: label}, ok
}

func (m Model) todayEntries(width int) (entries []termui.ListEntry, cursor int, empty []termui.Line) {
	groups := m.todayGroups()
	if note := m.todayNote(groups); note != nil {
		if len(groups) == 0 {
			return nil, 0, []termui.Line{note}
		}
		entries = append(entries, termui.ListEntry{Ln: note, Index: -1})
	}
	nameWidth := m.todayNameWidth(width)
	index := 0
	for _, group := range groups {
		entries = append(entries, termui.ListEntry{Ln: termui.SectionHeading(group.heading, width), Index: -1})
		for _, row := range group.rows {
			if index == m.todayCursor {
				cursor = len(entries)
			}
			entries = append(entries, termui.ListEntry{Ln: m.todayRowLine(row, nameWidth), Index: index})
			index++
		}
	}
	return entries, cursor, nil
}

func (m Model) todayNote(groups []todayGroup) termui.Line {
	switch {
	case m.reviewsProblem != "":
		return termui.Line{{Text: " Reviews could not be read: " + termui.Collapsed(m.reviewsProblem), Attr: termui.AttrRed}}
	case !m.reviewsListed:
		return termui.Dim(" Looking for reviews…")
	case len(groups) == 0 || groups[0].heading != "Waiting for you":
		return termui.Plain(" Nothing is waiting for you.")
	}
	return nil
}

func (m Model) todayNameWidth(listWidth int) int {
	longest := scopeWidth
	for _, review := range m.reviews {
		longest = max(longest, termui.TextWidth(review.Repository))
	}
	return max(scopeWidth, min(longest, listWidth/4))
}

func (m Model) todayRowLine(row todayRow, nameWidth int) termui.Line {
	switch row.id {
	case todaySuggestions:
		return termui.Line{
			{Text: termui.PadRight("Suggestions", nameWidth) + " " + strconv.Itoa(len(m.inventory.Suggestions)) + " to decide"},
			{Text: "  " + m.suggestionSummary(), Attr: termui.AttrDim},
		}
	case todayLearned:
		learned := m.learnedRules()
		return termui.Line{
			{Text: termui.PadRight(termui.Plural(len(learned), "rule"), nameWidth) + " "},
			{Text: termui.Collapsed(learned[0].Directive), Attr: termui.AttrDim},
		}
	}
	review := row.review
	open := ""
	if review.OpenComments > 0 {
		open = strconv.Itoa(review.OpenComments) + " open"
	}
	return termui.Line{
		{Text: termui.PadRight(termui.Truncate(review.Repository, nameWidth), nameWidth) + " "},
		{Text: termui.PadRight(shortAge(m.now, review.LastActivity), ageWidth) + termui.PadRight(open, openWidth), Attr: termui.AttrDim},
		{Text: termui.Collapsed(review.Title)},
	}
}

func (m Model) todayDetail(width int) []termui.Line {
	row, ok := m.selectedTodayRow()
	switch {
	case !ok:
		return nil
	case row.id == todaySuggestions:
		return m.suggestionKindLines()
	case row.id == todayLearned:
		lines := []termui.Line{}
		for i, rule := range m.learnedRules() {
			if i > 0 {
				lines = append(lines, nil)
			}
			lines = append(lines, termui.PlainLines(termui.Wrap(termui.Collapsed(rule.Directive), width))...)
			lines = append(lines, termui.Dim(scopeName(scopeOf(rule))+" · "+statusTag(rule)))
		}
		return lines
	}
	return m.reviewDetail(row.review, width)
}

func (m Model) suggestionKindLines() []termui.Line {
	lines := []termui.Line{}
	for _, group := range summaryGroups {
		if count := m.suggestionCount(group.kind); count > 0 {
			label := kindLabels[group.kind]
			lines = append(lines, termui.Line{{Text: termui.PadRight(label, kindWidth), Attr: kindAttrs[group.kind]}, {Text: " " + strconv.Itoa(count)}})
		}
	}
	return lines
}

func (m Model) reviewDetail(review Review, width int) []termui.Line {
	comments := ""
	if review.Round > 0 {
		comments = "round " + strconv.Itoa(review.Round) + " · " + strconv.Itoa(review.OpenComments) + " open"
	}
	lines := append(termui.PlainLines(termui.Wrap(termui.Collapsed(review.Title), width)), nil)
	for _, f := range []field{
		{label: "state", value: string(review.State)},
		{label: "comments", value: comments},
		{label: "active", value: longAge(m.now, review.LastActivity)},
		{label: "address", value: review.URL},
		{label: "branch", value: review.Branch},
		{label: "folder", value: review.Folder},
	} {
		lines = append(lines, termui.Labelled(f.label, f.value, width)...)
	}
	return lines
}

var ageUnits = []struct {
	length      time.Duration
	short, noun string
}{
	{24 * time.Hour, "d", "day"},
	{time.Hour, "h", "hour"},
	{time.Minute, "m", "minute"},
}

func shortAge(now, then time.Time) string {
	return aged(now, then, "now", func(count int, short, _ string) string { return strconv.Itoa(count) + short })
}

func longAge(now, then time.Time) string {
	return aged(now, then, "just now", func(count int, _, noun string) string { return termui.Plural(count, noun) + " ago" })
}

func aged(now, then time.Time, recent string, told func(count int, short, noun string) string) string {
	if then.IsZero() {
		return ""
	}
	for _, unit := range ageUnits {
		if count := int(now.Sub(then) / unit.length); count > 0 {
			return told(count, unit.short, unit.noun)
		}
	}
	return recent
}

func (m Model) footerMessage() string { return cmp.Or(m.message, m.opening) }
