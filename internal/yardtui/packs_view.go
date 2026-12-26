package yardtui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// notDeliveredText says why a pack rule does not reach sessions here.
var notDeliveredText = map[string]string{
	"muted":                 "muted",
	"pack_not_active_here":  "its pack does not reach this repository",
	"displaced_by_personal": "a personal rule hides it",
}

// packTitle is a pack as the Yard names it: its emoji and title, or its
// name.
func packTitle(pack preferences.InventoryPack) string {
	return cmp.Or(strings.TrimSpace(pack.Emoji+" "+pack.Title), pack.Name)
}

// packName is the pack filter's value as the Yard names it.
func (m Model) packName(name string) string {
	for _, pack := range m.inventory.Packs {
		if pack.Name == name {
			return packTitle(pack)
		}
	}
	return cmp.Or(name, "all")
}

// layerName is a selection layer in words, or "all".
func layerName(layer string) string {
	return cmp.Or(strings.ReplaceAll(layer, "_", " "), "all")
}

func packState(pack preferences.InventoryPack) string {
	if pack.Disabled {
		return "off"
	}
	return "on"
}

func packReach(pack preferences.InventoryPack) string {
	if len(pack.Reach) == 0 {
		return "everywhere"
	}
	return strings.Join(pack.Reach, ", ")
}

// packColumn is one column of the pack table: its heading, each pack's
// cell, and whether it lines up on the right, as numbers do.
type packColumn struct {
	heading string
	cell    func(preferences.InventoryPack) string
	right   bool
}

// packColumns are the pack table's columns after the state: the counts
// first, then the version and reach, which a narrow list cuts first, reach
// last since a repository path can be long; muted shows only when a pack
// has muted rules.
func packColumns(packs []preferences.InventoryPack) []packColumn {
	count := func(n func(preferences.InventoryPack) int) func(preferences.InventoryPack) string {
		return func(pack preferences.InventoryPack) string { return strconv.Itoa(n(pack)) }
	}
	columns := []packColumn{
		{"pack", packTitle, false},
		{"rules", count(func(pack preferences.InventoryPack) int { return pack.Rules }), true},
	}
	if slices.ContainsFunc(packs, func(pack preferences.InventoryPack) bool { return pack.Muted > 0 }) {
		columns = append(columns, packColumn{"muted", count(func(pack preferences.InventoryPack) int { return pack.Muted }), true})
	}
	return append(columns,
		packColumn{"sent", count(func(pack preferences.InventoryPack) int { return pack.Delivered }), true},
		packColumn{"tokens", func(pack preferences.InventoryPack) string { return thousands(pack.Tokens) }, true},
		packColumn{"version", func(pack preferences.InventoryPack) string {
			if pack.Version == "" {
				return ""
			}
			return "v" + pack.Version
		}, false},
		packColumn{"reach", packReach, false},
	)
}

// thousands is a token count in thousands: plain below 100, to one
// decimal below 10,000 (5.4k), whole from there (25k).
func thousands(count int) string {
	switch {
	case count < 100:
		return strconv.Itoa(count)
	case count < 9950:
		tenths := (count + 50) / 100
		return strconv.Itoa(tenths/10) + "." + strconv.Itoa(tenths%10) + "k"
	}
	return strconv.Itoa((count+500)/1000) + "k"
}

// packColumnGap separates the pack table's columns; packStateWidth fits
// "off" and its gap.
const (
	packColumnGap  = "  "
	packStateWidth = 5
)

// packTable is the pack list as a table: a dim heading row, then one row
// per pack with its state and its cells padded to each column's widest.
// A disabled pack's state and name are dim; the other cells always are.
func packTable(packs []preferences.InventoryPack) (heading termui.Line, rows []termui.Line) {
	columns := packColumns(packs)
	cells := make([][]string, len(packs))
	widths := make([]int, len(columns))
	for c, column := range columns {
		widths[c] = termui.TextWidth(column.heading)
		for p, pack := range packs {
			if c == 0 {
				cells[p] = make([]string, len(columns))
			}
			cells[p][c] = column.cell(pack)
			widths[c] = max(widths[c], termui.TextWidth(cells[p][c]))
		}
	}
	aligned := func(c int, text string) string {
		gap := strings.Repeat(" ", widths[c]-termui.TextWidth(text))
		if columns[c].right {
			return gap + text
		}
		return text + gap
	}
	// The heading starts under the rows' text, past the cursor and mark
	// cells the list adds to each row.
	headings := make([]string, len(columns))
	for c, column := range columns {
		headings[c] = aligned(c, column.heading)
	}
	heading = termui.Line{{Text: strings.TrimRight(strings.Repeat(" ", 4+packStateWidth)+strings.Join(headings, packColumnGap), " "), Attr: termui.AttrDim}}
	for p, pack := range packs {
		nameAttr := ""
		if pack.Disabled {
			nameAttr = termui.AttrDim
		}
		row := termui.Line{{Text: termui.PadRight(packState(pack), packStateWidth), Attr: nameAttr}, {Text: aligned(0, cells[p][0]) + packColumnGap, Attr: nameAttr}}
		rest := make([]string, 0, len(columns)-1)
		for c := 1; c < len(columns); c++ {
			rest = append(rest, aligned(c, cells[p][c]))
		}
		rows = append(rows, append(row, termui.Span{Text: strings.TrimRight(strings.Join(rest, packColumnGap), " "), Attr: termui.AttrDim}))
	}
	return heading, rows
}

func packDetail(pack preferences.InventoryPack, width int) []termui.Line {
	rules := termui.Plural(pack.Rules, "rule")
	if pack.Muted > 0 {
		rules += " · " + strconv.Itoa(pack.Muted) + " muted"
	}
	fields := []field{{"pack", pack.Name, ""}}
	if pack.Version != "" {
		fields = append(fields, field{"version", pack.Version, ""})
	}
	if pack.Source != "" {
		fields = append(fields, field{"source", pack.Source, ""})
	}
	fields = append(fields, field{"state", packState(pack), ""}, field{"rules", rules, ""}, field{"reach", packReach(pack), ""})
	if pack.Displaced > 0 {
		fields = append(fields, field{"hidden", termui.Plural(pack.Displaced, "rule") + " by personal rules", ""})
	}
	fields = append(fields, field{"sent", termui.Plural(pack.Delivered, "rule") + " to sessions in 7 days · " + thousands(pack.Tokens) + " tokens", ""})
	lines := append(termui.PlainLines(termui.Wrap(packTitle(pack), width)), nil)
	for _, f := range fields {
		lines = append(lines, termui.Labelled(f.label, f.value, width)...)
	}
	return lines
}
