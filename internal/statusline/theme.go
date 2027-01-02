package statusline

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/tools"
)

// tone is what an item is about, or what its figure means.
type tone int

const (
	aboutHunkyard tone = iota
	aboutSession
	aboutPlace
	aboutGit
	aboutUsage
	aboutCost
	quiet
	good
	amber
	red
	// ink is the text on a coloured block.
	ink
	toneCount
)

// palette holds a colour for each tone: a name of tools.ColorNames, gray, black,
// #rrggbb, or nothing for the colour of the terminal.
type palette [toneCount]string

var palettes = map[string]palette{
	"none":        {amber: "yellow", red: "red", ink: "black"},
	"terminal":    {aboutSession: "cyan", aboutPlace: "blue", aboutGit: "magenta", aboutUsage: "green", aboutCost: "yellow", quiet: "gray", good: "green", amber: "yellow", red: "red", ink: "black"},
	"catppuccin":  {"#b4befe", "#89b4fa", "#94e2d5", "#cba6f7", "#a6e3a1", "#fab387", "#9399b2", "#a6e3a1", "#f9e2af", "#f38ba8", "#1e1e2e"},
	"latte":       {"#7287fd", "#1e66f5", "#179299", "#8839ef", "#40a02b", "#fe640b", "#7c7f93", "#40a02b", "#df8e1d", "#d20f39", "#eff1f5"},
	"dracula":     {"#f8f8f2", "#8be9fd", "#bd93f9", "#ff79c6", "#50fa7b", "#ffb86c", "#8b9bc8", "#50fa7b", "#f1fa8c", "#ff5555", "#282a36"},
	"gruvbox":     {"#ebdbb2", "#83a598", "#8ec07c", "#d3869b", "#b8bb26", "#fe8019", "#a89984", "#b8bb26", "#fabd2f", "#fb4934", "#282828"},
	"nord":        {"#d8dee9", "#88c0d0", "#81a1c1", "#b48ead", "#a3be8c", "#d08770", "#8f9bb3", "#a3be8c", "#ebcb8b", "#bf616a", "#2e3440"},
	"rose-pine":   {"#e0def4", "#9ccfd8", "#c4a7e7", "#ebbcba", "#9ccfd8", "#f6c177", "#908caa", "#9ccfd8", "#f6c177", "#eb6f92", "#191724"},
	"tokyo-night": {"#c0caf5", "#7aa2f7", "#7dcfff", "#bb9af7", "#9ece6a", "#ff9e64", "#737aa2", "#9ece6a", "#e0af68", "#f7768e", "#1a1b26"},
}

// The blocks of a theme that leaves the colours to the terminal.
const (
	plainBlock = "gray"
	plainInk   = "white"
)

const (
	foreground = 30
	background = 40
)

// ColorCode draws text in color, and is empty for what is no colour.
func ColorCode(color string, terminal Terminal) string {
	return colors{terminal.HasTrueColor}.code(color, foreground)
}

// colors turns a colour into the code that the terminal understands.
type colors struct{ hasTrueColor bool }

// code is empty for a colour of no name. layer is foreground or background.
func (c colors) code(color string, layer int) string {
	if at := slices.Index(tools.ColorNames, color); at >= 0 {
		return fmt.Sprintf("\x1b[%dm", layer+1+at)
	}
	switch color {
	case "black":
		return fmt.Sprintf("\x1b[%dm", layer)
	case "gray":
		return fmt.Sprintf("\x1b[%dm", layer+60)
	}
	value, err := strconv.ParseUint(strings.TrimPrefix(color, "#"), 16, 24)
	if err != nil {
		return ""
	}
	r, g, b := value>>16, value>>8&0xff, value&0xff
	if c.hasTrueColor {
		return fmt.Sprintf("\x1b[%d;2;%d;%d;%dm", layer+8, r, g, b)
	}
	// The cube of the 256 colours has the levels 0, 95, 135, 175, 215 and 255.
	step := func(channel uint64) uint64 {
		switch {
		case channel < 48:
			return 0
		case channel < 115:
			return 1
		}
		return (channel - 35) / 40
	}
	return fmt.Sprintf("\x1b[%d;5;%dm", layer+8, 16+36*step(r)+6*step(g)+step(b))
}
