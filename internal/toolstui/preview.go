package toolstui

import (
	"strings"

	"github.com/BSH2409/hunkyard/internal/statusline"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// preview is what the status line at the bottom of the screen is doing.
type preview struct {
	// frame counts from the last key.
	frame int
	// command is the one that printed commandText.
	command, commandText string
}

// restFrames is how long the line stands still between two motions.
const restFrames = 8

// hasPreview is true for the tools that draw in the status line.
func (m Model) hasPreview() bool {
	row := m.selected()
	return (row.ID == tools.Statusline || row.ID == tools.Usage) && len(row.Options) > 0 && !m.showHelp
}

// previewedSettings are those that are set, with the one that the user is about to
// choose.
func (m Model) previewedSettings() tools.Switches {
	settings, option, p := m.settings(), m.selectedOption(), m.picker
	switch {
	case m.focus == onEditor:
		settings.Options[option.Key] = m.input
	case m.focus != onPicker || p.colors == itemsToColor:
	case option.Key == tools.StatuslinePreset:
		settings = settings.WithStatuslinePreset(p.chosen())
	case p.colors == colorsOfItem:
		settings.Options[option.Key] = settings.WithItemColor(p.item, p.chosen())
	case p.takesOne:
		settings.Options[option.Key] = p.chosen()
	default:
		settings.Options[option.Key] = strings.Join(p.values(), ", ")
	}
	return settings
}

// motions are those that the selected option is about, and none for the others.
func (m Model) motions() []statusline.Motion {
	if !m.hasPreview() || m.focus == onTools || m.settings().Option(tools.StatuslineAnimation) != "on" {
		return nil
	}
	return map[string][]statusline.Motion{
		tools.StatuslineAnimation:       {statusline.Sweep, statusline.Tick, statusline.Flash},
		tools.StatuslineAnimationSpeed:  {statusline.Sweep, statusline.Tick, statusline.Flash},
		tools.StatuslineRulesColor:      {statusline.Sweep},
		tools.StatuslineCorrectionColor: {statusline.Tick},
		tools.StatuslineBlockedColor:    {statusline.Flash},
	}[m.selectedOption().Key]
}

// commandToRun is the command of the status line while nobody knows what it prints.
func (m Model) commandToRun() string {
	command := m.settings().Option(tools.StatuslineCommand)
	if !m.hasPreview() || command == m.preview.command {
		return ""
	}
	return command
}

func (m Model) scene(settings tools.Switches) statusline.Scene {
	var scene statusline.Scene
	if motions := m.motions(); len(motions) > 0 {
		each := statusline.Frames(settings) + restFrames
		scene.Motion = motions[m.preview.frame/each%len(motions)]
		scene.Frame = m.preview.frame % each
	}
	if m.focus != onTools {
		key := m.selectedOption().Key
		scene.IsAtLimits = key == tools.StatuslineAmber || key == tools.StatuslineRed
	}
	switch command := settings.Option(tools.StatuslineCommand); {
	case command == "" || command != m.preview.command:
		scene.Command = "(your command)"
	case m.preview.commandText == "":
		scene.Command = "(your command printed nothing)"
	default:
		scene.Command = m.preview.commandText
	}
	return scene
}

// previewLines have the width that Claude Code gives the line, which keeps two
// columns free on each side.
func (m Model) previewLines(width int) []termui.Line {
	if !m.hasPreview() {
		return nil
	}
	settings, terminal := m.previewedSettings(), m.terminal
	terminal.Width = max(1, width-4)
	lines := statusline.Preview(settings, m.scene(settings), terminal)
	for i, line := range lines {
		lines[i] = append(termui.Plain("  "), line...)
	}
	return lines
}
