package statusline

import (
	"maps"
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

// Preview draws the line for a made-up session, with the colours the terminal of
// the screen has.
func Preview(settings tools.Switches, terminal Terminal) []termui.Line {
	if settings.Option(tools.StatuslineText) == "" {
		settings.Options = maps.Clone(settings.Options)
		settings.Options[tools.StatuslineText] = "(your text)"
	}
	hunkyard := "◆ Hunkyard: 12 rules · 4 pending"
	if settings.Option(tools.StatuslineHunkyard) == "full" {
		hunkyard += " · maint in 9h"
	}
	return Draw(settings, ReadSession([]byte(sample)), Surroundings{
		Hunkyard: termui.Plain(hunkyard), Command: "(your command)", Now: time.Unix(0, 0).UTC(), Home: "/home/you",
		Git: GitFigures{Branch: "main", Ahead: 1, Behind: 2, Staged: 2, Changed: 3, New: 1},
	}, terminal)
}
