package statusline

import (
	"fmt"
	"math"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// Surroundings is what the line shows that Claude Code does not send.
type Surroundings struct {
	// Hunkyard is its own part, which can carry the colours of an event.
	Hunkyard termui.Line
	Git      GitFigures
	Command  string
	Now      time.Time
	Home     string
}

// figures is everything an item can read.
type figures struct {
	Session
	Surroundings
	settings tools.Switches
}

// drawn is an item as it stands now. It is left out without a text.
type drawn struct {
	text string
	tone tone
}

type item struct {
	about tone
	emoji string
	glyph string // In a Nerd Font.
	draw  func(figures) drawn
}

var items = map[string]item{
	"model":  {aboutSession, "🧠", "\uf2db", func(f figures) drawn { return drawn{text: f.Model.Name} }},
	"effort": {aboutSession, "💪", "\uf0e4", func(f figures) drawn { return drawn{text: f.Effort.Level} }},
	"model-effort": {aboutSession, "🧠", "\uf2db", func(f figures) drawn {
		if f.Model.Name == "" || f.Effort.Level == "" {
			return drawn{text: f.Model.Name + f.Effort.Level}
		}
		return drawn{text: f.Model.Name + " · " + f.Effort.Level}
	}},
	"fast": {aboutSession, "⚡", "\uf0e7", func(f figures) drawn {
		if !f.IsFast {
			return drawn{}
		}
		return drawn{text: "fast"}
	}},
	"output-style": {aboutSession, "🎨", "\uf1fc", func(f figures) drawn {
		if f.OutputStyle.Name == "default" {
			return drawn{}
		}
		return drawn{text: f.OutputStyle.Name}
	}},
	"vim":     {aboutSession, "📝", "\ue62b", func(f figures) drawn { return drawn{text: f.Vim.Mode} }},
	"agent":   {aboutSession, "🤖", "\uf007", func(f figures) drawn { return drawn{text: f.Agent.Name} }},
	"session": {aboutSession, "💬", "\uf075", func(f figures) drawn { return drawn{text: f.Name} }},
	"version": {quiet, "📦", "\uf02b", func(f figures) drawn { return drawn{text: prefixed("v", f.Version)} }},

	"folder": {aboutPlace, "📁", "\uf07b", func(f figures) drawn { return drawn{text: f.folder()} }},
	"repository": {aboutPlace, "📚", "\uf09b", func(f figures) drawn {
		if f.Workspace.Repo.Name == "" {
			return drawn{}
		}
		return drawn{text: f.Workspace.Repo.Owner + "/" + f.Workspace.Repo.Name}
	}},

	"branch":  {aboutGit, "🌿", "\ue0a0", func(f figures) drawn { return drawn{text: f.Git.Branch} }},
	"changes": {aboutGit, "✨", "\uf040", func(f figures) drawn { return drawn{text: f.Git.changes()} }},
	"sync":    {aboutGit, "🔄", "\uf021", func(f figures) drawn { return drawn{text: counted("↑", f.Git.Ahead, "↓", f.Git.Behind)} }},
	"worktree": {aboutGit, "🌳", "\uf1bb", func(f figures) drawn {
		return drawn{text: f.labelled("worktree", f.Workspace.Worktree)}
	}},
	"pull-request": {aboutGit, "🔀", "\uf126", figures.pullRequest},

	"context": {aboutUsage, "📊", "\uf200", func(f figures) drawn { return f.percentage("context", limit{Used: f.Context.Used}) }},
	"tokens": {aboutUsage, "🔢", "\uf1ec", func(f figures) drawn {
		if f.Context.Tokens == 0 || f.Context.Window == 0 {
			return drawn{}
		}
		return drawn{text: shortCount(f.Context.Tokens) + "/" + shortCount(f.Context.Window)}
	}},
	"five-hours":  {aboutUsage, "⏳", "\uf252", func(f figures) drawn { return f.percentage("5h", f.Limits.FiveHours) }},
	"week":        {aboutUsage, "📅", "\uf073", func(f figures) drawn { return f.percentage("week", f.Limits.Week) }},
	"spend-limit": {aboutUsage, "🏦", "\uf19c", func(f figures) drawn { return f.percentage("spend", f.Limits.Spend) }},
	"cache":       {aboutUsage, "🧊", "\uf1c0", figures.cache},

	"cost": {aboutCost, "💰", "\uf155", func(f figures) drawn {
		if f.Cost.USD <= 0 {
			return drawn{}
		}
		return drawn{text: fmt.Sprintf("$%.2f", f.Cost.USD)}
	}},
	"cost-rate": {aboutCost, "🔥", "\uf06d", func(f figures) drawn {
		// In the first minute one reply looks like a fortune.
		spent := time.Duration(f.Cost.DurationMS) * time.Millisecond
		if f.Cost.USD <= 0 || spent < time.Minute {
			return drawn{}
		}
		return drawn{text: fmt.Sprintf("$%.2f/h", f.Cost.USD/spent.Hours())}
	}},
	"lines": {aboutGit, "📏", "\uf036", func(f figures) drawn {
		return drawn{text: counted("+", f.Cost.LinesAdded, "-", f.Cost.LinesRemoved)}
	}},
	"duration": {quiet, "⏰", "\uf017", func(f figures) drawn {
		return drawn{text: shortDuration(time.Duration(f.Cost.DurationMS) * time.Millisecond)}
	}},
	"clock": {quiet, "🕐", "\uf133", func(f figures) drawn {
		layout := "15:04"
		if f.settings.Option(tools.StatuslineClock) == "12h" {
			layout = "3:04 PM"
		}
		return drawn{text: f.Now.Format(layout)}
	}},

	"text":    {aboutSession, "📌", "\uf08d", func(f figures) drawn { return drawn{text: f.settings.Option(tools.StatuslineText)} }},
	"command": {aboutSession, "🔧", "\uf120", func(f figures) drawn { return drawn{text: f.Command} }},
}

func prefixed(prefix, text string) string {
	if text == "" {
		return ""
	}
	return prefix + text
}

// counted leaves out a zero.
func counted(firstSign string, first int, secondSign string, second int) string {
	var parts []string
	if first > 0 {
		parts = append(parts, fmt.Sprintf("%s%d", firstSign, first))
	}
	if second > 0 {
		parts = append(parts, fmt.Sprintf("%s%d", secondSign, second))
	}
	return strings.Join(parts, " ")
}

func shortCount(count int) string {
	switch {
	case count >= 1_000_000:
		return strings.Replace(fmt.Sprintf("%.1fM", float64(count)/1_000_000), ".0M", "M", 1)
	case count >= 1000:
		return fmt.Sprintf("%dk", count/1000)
	}
	return strconv.Itoa(count)
}

// shortDuration has the two largest units, and is empty below a minute.
func shortDuration(length time.Duration) string {
	minutes := int(length.Minutes())
	days, hours, minutes := minutes/(24*60), minutes/60%24, minutes%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm", minutes)
	}
	return ""
}

func (f figures) labelled(label, text string) string {
	if text == "" || !f.settings.IsOptionOn(tools.StatuslineLabels) {
		return text
	}
	return label + " " + text
}

func (f figures) percentage(label string, used limit) drawn {
	if used.Used == nil {
		return drawn{}
	}
	shown := int(math.Round(*used.Used))
	text := fmt.Sprintf("%d%%", shown)
	if bar := f.bar(shown); bar != "" {
		text = bar + " " + text
	}
	if left := shortDuration(time.Unix(used.ResetsAt, 0).Sub(f.Now)); left != "" && f.settings.IsOptionOn(tools.StatuslineResets) {
		text += " (" + left + ")"
	}
	figure := drawn{text: f.labelled(label, text)}
	switch {
	case shown >= f.settings.Number(tools.StatuslineRed):
		figure.tone = red
	case shown >= f.settings.Number(tools.StatuslineAmber):
		figure.tone = amber
	}
	return figure
}

func (f figures) bar(percent int) string {
	cells, isKnown := map[string][2]string{"blocks": {"█", "░"}, "line": {"━", "┄"}, "dots": {"●", "○"}, "ascii": {"#", "-"}}[f.settings.Option(tools.StatuslineBar)]
	if !isKnown {
		return ""
	}
	width := f.settings.Number(tools.StatuslineBarWidth)
	full := min(width, int(math.Round(float64(percent*width)/100)))
	return strings.Repeat(cells[0], full) + strings.Repeat(cells[1], width-full)
}

func (f figures) cache() drawn {
	if f.Cache == nil {
		return drawn{}
	}
	if !f.Cache.IsWarm {
		return drawn{text: f.labelled("cache", "cold"), tone: amber}
	}
	if f.Cache.HitRatio == nil {
		return drawn{}
	}
	text := fmt.Sprintf("%.0f%%", 100**f.Cache.HitRatio)
	if f.Cache.ExpiresAt != nil && f.settings.IsOptionOn(tools.StatuslineResets) {
		if left := shortDuration(time.Unix(*f.Cache.ExpiresAt, 0).Sub(f.Now)); left != "" {
			text += " (" + left + ")"
		}
	}
	return drawn{text: f.labelled("cache", text)}
}

func (f figures) pullRequest() drawn {
	if f.PullRequest.Number == 0 {
		return drawn{}
	}
	label, sign := "PR", "#"
	if f.PullRequest.Kind == "mr" {
		label, sign = "MR", "!"
	}
	text := f.labelled(label, fmt.Sprintf("%s%d", sign, f.PullRequest.Number))
	if f.PullRequest.Review != "" {
		text += " " + strings.ReplaceAll(f.PullRequest.Review, "_", " ")
	}
	return drawn{text: text, tone: map[string]tone{"approved": good, "changes_requested": red}[f.PullRequest.Review]}
}

func (f figures) folder() string {
	if f.Workspace.Dir == "" {
		return ""
	}
	// Claude Code on Windows can send either slash.
	dir, home := filepath.ToSlash(f.Workspace.Dir), filepath.ToSlash(f.Home)
	form := f.settings.Option(tools.StatuslineFolder)
	if form == "name" {
		return path.Base(dir)
	}
	if rest, isInHome := strings.CutPrefix(dir+"/", home+"/"); isInHome && home != "" {
		dir = path.Join("~", rest)
	}
	if form == "full" {
		return dir
	}
	parts := strings.Split(dir, "/")
	for i, part := range parts[:len(parts)-1] {
		kept := 1
		if strings.HasPrefix(part, ".") {
			kept = 2
		}
		letters := []rune(part)
		parts[i] = string(letters[:min(len(letters), kept)])
	}
	return strings.Join(parts, "/")
}
