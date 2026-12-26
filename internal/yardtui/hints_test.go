package yardtui

import (
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/termui"
)

func TestViewFooter(t *testing.T) {
	tests := []struct {
		name       string
		keys       []termui.Key
		width      int
		prefix     string // the plain footer starts with it
		suffix     string // and ends with it
		bold, dim  []string
		notContain []string
	}{
		{
			name: "item keys left, global keys right", keys: keys("2"), width: 212,
			prefix: " enter actions   a accept   g rescope", suffix: "n new rule   P polish   M model   ←→ tabs   ? help   q quit ",
			bold: []string{"enter", "a", "space", "/"}, dim: []string{"n new rule   P polish   M model   ←→ tabs"},
		},
		{
			name: "a message replaces the item keys", keys: keys("2 j j a"), width: 120,
			prefix: " Only candidate or dormant rules can be accepted.", suffix: "? help   q quit ",
			notContain: []string{"g rescope"},
		},
		{
			name: "a narrow message keeps help and quit", keys: keys("2 j j a"), width: 40,
			prefix: " Only candidate", suffix: "? help   q quit ",
		},
		{
			name: "a form shows only its keys", keys: keys("2 e"), width: 120,
			prefix: " enter confirm   esc cancel", bold: []string{"enter", "esc"}, notContain: []string{"q quit"},
		},
		{name: "help", keys: keys("?"), width: 120, prefix: " any key closes help"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(fixtureInventory()), tc.keys)
			raw := m.View(tc.width, 30)[29]
			footer := stripANSI(raw)
			if !strings.HasPrefix(footer, tc.prefix) || !strings.HasSuffix(footer, tc.suffix) || termui.TextWidth(footer) > tc.width {
				t.Errorf("footer = %q, want prefix %q and suffix %q", footer, tc.prefix, tc.suffix)
			}
			for _, key := range tc.bold {
				if !strings.Contains(raw, termui.AttrBold+key+termui.AttrReset) {
					t.Errorf("key %q is not bold: %q", key, raw)
				}
			}
			for _, text := range tc.dim {
				if !strings.Contains(raw, termui.AttrDim+text) {
					t.Errorf("%q is not dim: %q", text, raw)
				}
			}
			for _, text := range tc.notContain {
				if strings.Contains(footer, text) {
					t.Errorf("footer has %q: %q", text, footer)
				}
			}
		})
	}
}

func TestViewFooterKeepsHelpAndQuit(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("2"))
	tests := []struct {
		width int
		want  []string
	}{
		{80, []string{"a accept", "…", "? help", "q quit"}},
		{30, []string{"q quit"}},
	}
	for _, tc := range tests {
		lines := plainScreen(m.View(tc.width, 24))
		footer := lines[len(lines)-1]
		for _, want := range tc.want {
			if !strings.Contains(footer, want) {
				t.Errorf("width %d: footer %q lacks %q", tc.width, footer, want)
			}
		}
	}
}
