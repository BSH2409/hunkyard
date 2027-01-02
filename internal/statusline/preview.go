package statusline

import (
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// sample has something to say for every item.
const sample = `{
	"session_name": "checkout", "cwd": "/home/you/projects/shop", "version": "2.1.358", "fast_mode": true,
	"model": {"display_name": "Opus 5.6"}, "effort": {"level": "high"}, "output_style": {"name": "concise"},
	"vim": {"mode": "NORMAL"}, "agent": {"name": "reviewer"},
	"workspace": {"git_worktree": "checkout", "repo": {"owner": "octocat", "name": "shop"}},
	"pr": {"number": 42, "review_state": "approved"},
	"cost": {"total_cost_usd": 3.2, "total_duration_ms": 4320000, "total_lines_added": 156, "total_lines_removed": 23},
	"context_window": {"total_input_tokens": 84000, "context_window_size": 200000, "used_percentage": 42},
	"rate_limits": {"five_hour": {"used_percentage": 78, "resets_at": 7800}, "seven_day": {"used_percentage": 18, "resets_at": 277200}, "spend_limit": {"used_percentage": 35, "resets_at": 360000}},
	"prompt_cache": {"warm": true, "hit_ratio": 0.87, "expires_at": 240}
}`

// Scene is what the made-up session of a preview is doing.
type Scene struct {
	// Motion is empty while Hunkyard's text stands still.
	Motion Motion
	Frame  int
	// IsAtLimits puts the context where figures turn amber, and the five hours where
	// they turn red.
	IsAtLimits bool
	// Command is what the user's command printed.
	Command string
}

// Preview draws the line for a made-up session as Claude Code shows it, with what
// the plugin adds.
func Preview(settings tools.Switches, scene Scene, terminal Terminal) []termui.Line {
	settings.Options = maps.Clone(settings.Options)
	if settings.Options == nil {
		settings.Options = map[string]string{}
	}
	if settings.Option(tools.StatuslineText) == "" {
		settings.Options[tools.StatuslineText] = "(your text)"
	}
	session := ReadSession([]byte(sample))
	if scene.IsAtLimits {
		amber, red := float64(settings.Number(tools.StatuslineAmber)), float64(settings.Number(tools.StatuslineRed))
		session.Context.Used, session.Limits.FiveHours.Used = &amber, &red
	}
	hunkyard := "◆ Hunkyard: 12 rules · 4 pending"
	if settings.Option(tools.StatuslineHunkyard) == "full" {
		hunkyard += " · maint in 9h · polish in 4h"
	}
	around := Surroundings{
		Hunkyard: termui.Plain(hunkyard), Command: scene.Command, Now: time.Unix(0, 0).UTC(), Home: "/home/you",
		Git: GitFigures{Branch: "main", Ahead: 1, Behind: 2, Staged: 2, Changed: 3, New: 1},
	}
	if scene.Motion != "" {
		around.Hunkyard = animated(hunkyard, scene.Motion, scene.Frame, settings, inkOfHunkyard(settings), terminal)
	}
	lines := Draw(settings, session, around, terminal)
	if settings.IsOn(tools.Claude, tools.Usage) {
		lines = withUsage(lines, usageFigures(settings, session), terminal.Width)
	}
	return lines
}

// inkOfHunkyard is the colour of Hunkyard's text while nothing lights it.
func inkOfHunkyard(settings tools.Switches) string {
	colors := palettes[settings.Option(tools.StatuslineTheme)]
	color, hasOwn := settings.ItemColors()[hunkyardItem]
	if !hasOwn {
		color = colors[aboutHunkyard]
	}
	switch {
	case settings.Option(tools.StatuslineStyle) == "plain":
		return color
	case color == "":
		return plainInk
	}
	return colors[ink]
}

// usageFigures and withUsage do what the tool Usage figures does in
// integrations/claude-code-tools/hooks/usage.ts.
func usageFigures(settings tools.Switches, session Session) termui.Line {
	isWanted := func(key, item string) bool {
		shown := false
		for _, other := range settings.List(tools.StatuslineItems) {
			shown = shown || other == item
		}
		return settings.IsOptionOn(key) && !shown
	}
	var line termui.Line
	percentage := func(key, item, label string, used *float64) {
		if used == nil || !isWanted(key, item) {
			return
		}
		figure := termui.Span{Text: fmt.Sprintf("%s %.0f%%", label, *used)}
		switch {
		case int(*used) >= settings.Number(tools.StatuslineRed):
			figure.Attr = termui.AttrRed
		case int(*used) >= settings.Number(tools.StatuslineAmber):
			figure.Attr = termui.AttrYellow
		}
		line = append(line, figure)
	}
	percentage(tools.UsageContext, "context", "context", session.Context.Used)
	percentage(tools.UsageFiveHours, "five-hours", "5h", session.Limits.FiveHours.Used)
	percentage(tools.UsageWeek, "week", "week", session.Limits.Week.Used)
	if isWanted(tools.UsageCost, "cost") {
		line = append(line, termui.Span{Text: fmt.Sprintf("$%.2f", session.Cost.USD)})
	}
	return line
}

// withUsage ends the last line with as many figures as fit. They take their room
// from the gap before the right edge.
func withUsage(lines []termui.Line, figures termui.Line, width int) []termui.Line {
	var last termui.Line
	if len(lines) > 0 {
		last = lines[len(lines)-1]
	}
	for count := len(figures); count > 0; count-- {
		var added termui.Line
		for i, figure := range figures[:count] {
			if i > 0 || len(last) > 0 {
				added = append(added, termui.Span{Text: "  "})
			}
			added = append(added, figure)
		}
		line := withRoomFor(last, termui.LineWidth(added), width)
		if line = append(line, added...); width > 0 && termui.LineWidth(line) > width {
			continue
		}
		if len(lines) == 0 {
			return []termui.Line{line}
		}
		return append(lines[:len(lines)-1:len(lines)-1], line)
	}
	return lines
}

func withRoomFor(line termui.Line, added, width int) termui.Line {
	line = append(termui.Line(nil), line...)
	missing := termui.LineWidth(line) + added - width
	if width <= 0 || missing <= 0 {
		return line
	}
	for i, span := range line {
		if len(span.Text)-missing >= narrowestGap && strings.Trim(span.Text, " ") == "" {
			line[i].Text = span.Text[missing:]
			return line
		}
	}
	return line
}
