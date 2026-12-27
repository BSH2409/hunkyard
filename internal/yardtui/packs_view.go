package yardtui

import (
	"cmp"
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

// packRow is one pack in the list: on or off, its name, then its version,
// rules, muted rules, reach and last week's deliveries, dim.
func packRow(pack preferences.InventoryPack) termui.Line {
	details := []string{}
	if pack.Version != "" {
		details = append(details, "v"+pack.Version)
	}
	details = append(details, termui.Plural(pack.Rules, "rule"))
	if pack.Muted > 0 {
		details = append(details, strconv.Itoa(pack.Muted)+" muted")
	}
	details = append(details, packReach(pack), strconv.Itoa(pack.Delivered)+" sent · "+strconv.Itoa(pack.Tokens)+" tokens")
	state := packState(pack)
	attr := ""
	if pack.Disabled {
		attr = termui.AttrDim
	}
	return termui.Line{
		{Text: state, Attr: attr},
		{Text: strings.Repeat(" ", statusWidth+1-termui.TextWidth(state)) + packTitle(pack) + "  "},
		{Text: strings.Join(details, " · "), Attr: termui.AttrDim},
	}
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
	fields = append(fields, field{"sent", termui.Plural(pack.Delivered, "rule") + " to sessions in 7 days · " + strconv.Itoa(pack.Tokens) + " tokens", ""})
	lines := append(termui.PlainLines(termui.Wrap(packTitle(pack), width)), nil)
	for _, f := range fields {
		lines = append(lines, termui.Labelled(f.label, f.value, width)...)
	}
	return lines
}
