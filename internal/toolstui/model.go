// Package toolstui is the screen of hunkyard tools.
package toolstui

import (
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

type State string

const (
	AlwaysOn State = "always on"
	On       State = "on"
	Off      State = "off"
	BuiltIn  State = "built in"
	// NeedsApproval is a tool that is on but whose hooks the user has not trusted.
	NeedsApproval State = "needs approval"
	NotAvailable  State = "not available"
)

type HostState struct {
	State  State  `json:"state"`
	Detail string `json:"detail,omitempty"`
}

type Row struct {
	ID                string    `json:"id"`
	Name              string    `json:"name"`
	IsOptional        bool      `json:"optional"`
	IsOptionalInCodex bool      `json:"optional_in_codex"`
	Claude            HostState `json:"claude"`
	Codex             HostState `json:"codex"`
}

func (r Row) on(host tools.Host) (state HostState, hasSwitch bool) {
	if host == tools.Codex {
		return r.Codex, r.IsOptionalInCodex
	}
	return r.Claude, r.IsOptional
}

type Setup interface {
	Tools() ([]Row, error)
	Switch(host tools.Host, id string, on bool) error
}

const (
	effectQuit   = "quit"
	effectSwitch = "switch"
)

type effect struct {
	kind string
	host tools.Host
	id   string
	on   bool
}

type Model struct {
	rows   []Row
	cursor int
	// host is the column whose tools the keys switch.
	host tools.Host
	// busy is the tool being switched.
	busy    string
	failure string
	message string
}

func (m Model) loaded(rows []Row, err error) Model {
	m.busy, m.failure = "", ""
	if len(rows) > 0 {
		m.rows, m.cursor = rows, termui.Clamped(m.cursor, len(rows))
	}
	if err != nil {
		m.failure = err.Error()
	}
	return m
}

func (m Model) handled(key termui.Key, width, height int) (Model, *effect) {
	switch mouse := key.Mouse; {
	case key.Pasted || mouse != nil && mouse.Wheel != 0:
		return m, nil
	case mouse != nil:
		return m.clicked(mouse.X, mouse.Y, width, height)
	}
	return m.update(key)
}

func (m Model) update(key termui.Key) (Model, *effect) {
	name := termui.KeyName(key)
	if name == "ctrl+c" || name == "q" {
		return m, &effect{kind: effectQuit}
	}
	if m.busy != "" {
		return m, nil
	}
	switch name {
	case "tab":
		if m.host == tools.Codex {
			m.host = tools.Claude
		} else {
			m.host = tools.Codex
		}
	case "enter", " ":
		if len(m.rows) == 0 {
			return m, nil
		}
		row := m.rows[m.cursor]
		state, hasSwitch := row.on(m.host)
		if !hasSwitch {
			return m, nil
		}
		m.busy, m.failure, m.message = row.ID, "", ""
		return m, &effect{kind: effectSwitch, host: m.host, id: row.ID, on: state.State != On && state.State != NeedsApproval}
	default:
		m.cursor = termui.MovedCursor(m.cursor, len(m.rows), name)
	}
	return m, nil
}

func (m Model) clicked(x, y, width, height int) (Model, *effect) {
	target, ok := m.frame(width, height).At(x, y)
	if !ok {
		return m, nil
	}
	if target.Kind == termui.ClickRow {
		if m.busy != "" {
			return m, nil
		}
		m.cursor = target.Index
		if host, ok := hostAt(x, width); ok {
			m.host = host
		}
		return m.update(termui.KeyNamed("enter"))
	}
	return m.update(termui.KeyNamed(target.Key))
}

func (m Model) switched(change effect, err error) Model {
	if change.host == tools.Claude && change.id == tools.CopyButton && change.on && err == nil {
		m.message = "Test it with /hunkyard tools in Claude Code"
	}
	return m
}

func (m Model) areaLines(width int) []termui.Line {
	switch {
	case m.failure != "":
		return stylish(termui.Wrap(m.failure, width), termui.AttrRed)
	case len(m.rows) > 0:
		if state, _ := m.rows[m.cursor].on(m.host); state.State != BuiltIn {
			return stylish(termui.Wrap(state.Detail, width), termui.AttrDim)
		}
	}
	return nil
}

func stylish(texts []string, attr string) []termui.Line {
	lines := termui.PlainLines(texts)
	for i, line := range lines {
		lines[i] = termui.Styled(line, attr)
	}
	return lines
}
