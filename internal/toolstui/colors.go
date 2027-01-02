package toolstui

import (
	"slices"

	"github.com/BSH2409/hunkyard/internal/statusline"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// colorList is what a picker of colours has in its rows.
type colorList int

const (
	noColors colorList = iota
	// allColors are for an option that is one colour.
	allColors
	// itemsToColor are the items of the status line, and colorsOfItem the colours
	// for the one that the user took.
	itemsToColor
	colorsOfItem
)

func colorChoices() []tools.Choice {
	var choices []tools.Choice
	for _, name := range append(slices.Clone(tools.ColorNames), "gray") {
		choices = append(choices, tools.Choice{Value: name})
	}
	return choices
}

func (m Model) choosingColor() Model {
	m = m.listed(colorChoices(), nil)
	m.picker.isClosed, m.picker.colors = true, allColors
	return m
}

// choosingItemToColor lists what the line shows, with the cursor on item.
func (m Model) choosingItemToColor(item string) Model {
	settings := m.selected().settings()
	own, list := settings.ItemColors(), picker{takesOne: true, isClosed: true, colors: itemsToColor}
	for _, shown := range settings.List(tools.StatuslineItems) {
		if tools.IsArrangement(shown) {
			continue
		}
		if shown == item {
			list.cursor = len(list.choices)
		}
		detail := own[shown]
		if detail == "" {
			detail = "the theme's colour"
		}
		list.choices = append(list.choices, tools.Choice{Value: shown, Detail: detail})
	}
	m.focus, m.picker = onPicker, list
	return m
}

func (m Model) choosingColorOf(item string) Model {
	own := m.selected().settings().ItemColors()[item]
	list := picker{takesOne: true, isClosed: true, colors: colorsOfItem, item: item, picked: map[string]bool{own: true}}
	list.choices = append([]tools.Choice{{}}, colorChoices()...)
	isOwn := func(choice tools.Choice) bool { return choice.Value == own }
	if !slices.ContainsFunc(list.choices, isOwn) {
		list.choices = append(list.choices, tools.Choice{Value: own})
	}
	list.cursor = slices.IndexFunc(list.choices, isOwn)
	m.picker = list
	return m
}

// swatch shows the colour that a row of a list is about.
func (m Model) swatch(choice tools.Choice) termui.Line {
	switch m.picker.colors {
	case noColors:
		return nil
	case itemsToColor:
		return m.painted(choice.Detail)
	}
	return m.painted(choice.Value)
}

func (m Model) painted(color string) termui.Line {
	if !tools.IsColor(color) {
		return termui.Plain("  ")
	}
	return termui.Line{{Text: "■ ", Attr: statusline.ColorCode(color, m.terminal)}}
}
