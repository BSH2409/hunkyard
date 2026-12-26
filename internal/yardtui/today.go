package yardtui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

// ReviewState is what a review is doing.
type ReviewState string

const (
	ReviewWaiting      ReviewState = "waiting for you"
	ReviewAgentWorking ReviewState = "agent working"
	ReviewUnreachable  ReviewState = "not answering"
	ReviewPaused       ReviewState = "paused"
)

// Review is one review on this machine as Today lists it.
type Review struct {
	Key          string
	Title        string
	Repository   string
	Branch       string
	Folder       string
	State        ReviewState
	Round        int
	OpenComments int
	URL          string // "" while paused
	LastActivity time.Time
}

// The rows of Today that are not reviews; a review's row has its key.
const (
	todaySuggestions = "suggestions"
	todayLearned     = "learned"
)

// learnedDays is how many days back a rule counts as learned lately.
const learnedDays = 7

// A review row is "repository  age  open comments  title".
const (
	ageWidth  = 4
	openWidth = 8
)

// todayGroup is a heading of Today and the rows under it.
type todayGroup struct {
	heading string
	rows    []todayRow
}

// todayRow is one thing Today offers: a review, the suggestions or the
// rules learned lately.
type todayRow struct {
	id     string
	review Review // zero on the other rows
}

// todayGroups is Today from what needs the user to what only informs,
// without the groups that have nothing.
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

// learnedRules is the live personal rules created in the last learnedDays,
// newest first.
func (m Model) learnedRules() []preferences.InventoryRule {
	learned := slices.DeleteFunc(slices.Clone(m.inventory.Rules), func(rule preferences.InventoryRule) bool { return !m.isLearned(rule) })
	slices.SortStableFunc(learned, func(a, b preferences.InventoryRule) int { return createdAt(b).Compare(createdAt(a)) })
	return learned
}

func (m Model) isLearned(rule preferences.InventoryRule) bool {
	created := createdAt(rule)
	return isLive(rule) && rule.IsEditable && !created.IsZero() && created.After(m.now.AddDate(0, 0, -learnedDays))
}

// createdAt is the zero time for a rule whose creation time is unknown.
func createdAt(rule preferences.InventoryRule) time.Time {
	created, _ := time.Parse(time.RFC3339, rule.CreatedAt)
	return created
}

// ReviewsListed takes the reviews read at now, newest activity first, or
// why reading them failed, which keeps the ones listed before. The
// selection stays on its row wherever that moves; the first list instead
// selects what comes first, unless the user has moved.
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

// withTodayRow selects the row id, or when it is gone the one now in its
// place.
func (m Model) withTodayRow(id string) Model {
	rows := m.todayRows()
	if index := slices.IndexFunc(rows, func(row todayRow) bool { return row.id == id }); index >= 0 {
		m.todayCursor = index
	}
	m.todayCursor = clamped(m.todayCursor, len(rows))
	return m
}

// openTodayRow does what the selected row is for: it opens or resumes the
// review, or shows the suggestions or the rules learned lately.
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

// ReviewOpened ends the opening of a review at url. An err with a url
// means only the browser did not open.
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

// todayEnterHint is what enter does on the selected row, or false when
// there is none.
func (m Model) todayEnterHint() (keyHint, bool) {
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
	return keyHint{"enter", label}, ok
}

// todayEntries is Today's list. A note about reviews still being looked
// for, or that nothing waits, stands where the waiting rows would.
func (m Model) todayEntries(width int) (entries []listEntry, cursor int, empty []line) {
	groups := m.todayGroups()
	if note := m.todayNote(groups); note != nil {
		if len(groups) == 0 {
			return nil, 0, []line{note}
		}
		entries = append(entries, listEntry{ln: note, index: -1})
	}
	nameWidth := m.todayNameWidth(width)
	index := 0
	for _, group := range groups {
		entries = append(entries, listEntry{ln: sectionHeading(group.heading, width), index: -1})
		for _, row := range group.rows {
			if index == m.todayCursor {
				cursor = len(entries)
			}
			entries = append(entries, listEntry{ln: m.todayRowLine(row, nameWidth), index: index})
			index++
		}
	}
	return entries, cursor, nil
}

func (m Model) todayNote(groups []todayGroup) line {
	switch {
	case m.reviewsProblem != "":
		return line{{text: " Reviews could not be read: " + collapsed(m.reviewsProblem), attr: ansiRed}}
	case !m.reviewsListed:
		return dim(" Looking for reviews…")
	case len(groups) == 0 || groups[0].heading != "Waiting for you":
		return plain(" Nothing is waiting for you.")
	}
	return nil
}

// todayNameWidth is the first column's width: the longest repository name, up
// to a quarter of the list.
func (m Model) todayNameWidth(listWidth int) int {
	longest := scopeWidth
	for _, review := range m.reviews {
		longest = max(longest, textWidth(review.Repository))
	}
	return max(scopeWidth, min(longest, listWidth/4))
}

func (m Model) todayRowLine(row todayRow, nameWidth int) line {
	switch row.id {
	case todaySuggestions:
		return line{
			{text: padRight("Suggestions", nameWidth) + " " + strconv.Itoa(len(m.inventory.Suggestions)) + " to decide"},
			{text: "  " + m.suggestionSummary(), attr: ansiDim},
		}
	case todayLearned:
		learned := m.learnedRules()
		return line{
			{text: padRight(plural(len(learned), "rule"), nameWidth) + " "},
			{text: collapsed(learned[0].Directive), attr: ansiDim},
		}
	}
	review := row.review
	open := ""
	if review.OpenComments > 0 {
		open = strconv.Itoa(review.OpenComments) + " open"
	}
	return line{
		{text: padRight(truncate(review.Repository, nameWidth), nameWidth) + " "},
		{text: padRight(shortAge(m.now, review.LastActivity), ageWidth) + padRight(open, openWidth), attr: ansiDim},
		{text: collapsed(review.Title)},
	}
}

// todayDetail is the selected row in full.
func (m Model) todayDetail(width int) []line {
	row, ok := m.selectedTodayRow()
	switch {
	case !ok:
		return nil
	case row.id == todaySuggestions:
		return m.suggestionKindLines()
	case row.id == todayLearned:
		lines := []line{}
		for i, rule := range m.learnedRules() {
			if i > 0 {
				lines = append(lines, nil)
			}
			lines = append(lines, plainLines(wrap(collapsed(rule.Directive), width))...)
			lines = append(lines, dim(scopeName(scopeOf(rule))+" · "+statusTag(rule)))
		}
		return lines
	}
	return m.reviewDetail(row.review, width)
}

// suggestionKindLines counts the suggestions of each kind, one to a line.
func (m Model) suggestionKindLines() []line {
	lines := []line{}
	for _, group := range summaryGroups {
		if count := m.suggestionCount(group.kind); count > 0 {
			label := kindLabels[group.kind]
			lines = append(lines, line{{text: padRight(label, kindWidth), attr: kindAttrs[group.kind]}, {text: " " + strconv.Itoa(count)}})
		}
	}
	return lines
}

func (m Model) reviewDetail(review Review, width int) []line {
	comments := ""
	if review.Round > 0 {
		comments = "round " + strconv.Itoa(review.Round) + " · " + strconv.Itoa(review.OpenComments) + " open"
	}
	lines := append(plainLines(wrap(collapsed(review.Title), width)), nil)
	for _, f := range []field{
		{label: "state", value: string(review.State)},
		{label: "comments", value: comments},
		{label: "active", value: longAge(m.now, review.LastActivity)},
		{label: "address", value: review.URL},
		{label: "branch", value: review.Branch},
		{label: "folder", value: review.Folder},
	} {
		lines = append(lines, labelled(f.label, f.value, width)...)
	}
	return lines
}

// ageUnits are the units an age is told in, largest first.
var ageUnits = []struct {
	length      time.Duration
	short, noun string
}{
	{24 * time.Hour, "d", "day"},
	{time.Hour, "h", "hour"},
	{time.Minute, "m", "minute"},
}

// shortAge is "3d", "5m" or "now", or "" for an unknown time.
func shortAge(now, then time.Time) string {
	return aged(now, then, "now", func(count int, short, _ string) string { return strconv.Itoa(count) + short })
}

// longAge is "3 days ago" or "just now", or "" for an unknown time.
func longAge(now, then time.Time) string {
	return aged(now, then, "just now", func(count int, _, noun string) string { return plural(count, noun) + " ago" })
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

// sectionHeading is headingLine with its text bold.
func sectionHeading(text string, width int) line {
	rule := strings.Repeat("─", max(0, width-textWidth(text)-4))
	return line{{text: "── ", attr: ansiDim}, {text: text, attr: ansiBold}, {text: " " + rule, attr: ansiDim}}
}

// headingLine is "── text ───" across width cells.
func headingLine(text string, width int) line {
	label := "── " + text + " "
	return dim(label + strings.Repeat("─", max(0, width-textWidth(label))))
}

// footerMessage is the message, or while a review opens, that it does.
func (m Model) footerMessage() string { return cmp.Or(m.message, m.opening) }
