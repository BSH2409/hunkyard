// Package toolstui is the screen of hunkyard tools.
package toolstui

import (
	"strings"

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
	NeedsWebhook      bool      `json:"needs_webhook,omitempty"`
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
	SetWebhook(address string) error
}

const (
	effectQuit    = "quit"
	effectSwitch  = "switch"
	effectWebhook = "webhook"
)

type effect struct {
	kind string
	host tools.Host
	id   string
	on   bool
	// address is the webhook to set.
	address string
}

func (e effect) apply(setup Setup) error {
	if e.kind == effectWebhook {
		return setup.SetWebhook(e.address)
	}
	return setup.Switch(e.host, e.id, e.on)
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
	// isSettingWebhook shows the form for webhook instead of the list.
	isSettingWebhook bool
	webhook          string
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
	case key.Pasted && m.isSettingWebhook:
		return m.updateWebhook(key)
	case key.Pasted || mouse != nil && mouse.Wheel != 0:
		return m, nil
	case mouse != nil:
		return m.clicked(mouse.X, mouse.Y, width, height)
	}
	return m.update(key)
}

func (m Model) update(key termui.Key) (Model, *effect) {
	name := termui.KeyName(key)
	if m.isSettingWebhook && name != "ctrl+c" {
		return m.updateWebhook(key)
	}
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
		if row.NeedsWebhook {
			return m.askingForWebhook(), nil
		}
		m.busy, m.failure, m.message = row.ID, "", ""
		return m, &effect{kind: effectSwitch, host: m.host, id: row.ID, on: state.State != On && state.State != NeedsApproval}
	case "w":
		if m.canChangeWebhook() {
			return m.askingForWebhook(), nil
		}
	default:
		m.cursor = termui.MovedCursor(m.cursor, len(m.rows), name)
	}
	return m, nil
}

func (m Model) canChangeWebhook() bool {
	return m.host == tools.Claude && len(m.rows) > 0 && m.rows[m.cursor].ID == tools.Notify
}

func (m Model) askingForWebhook() Model {
	m.isSettingWebhook, m.webhook, m.failure, m.message = true, "", "", ""
	return m
}

func (m Model) updateWebhook(key termui.Key) (Model, *effect) {
	name := termui.KeyName(key)
	switch address := strings.TrimSpace(m.webhook); {
	case m.busy != "":
	case name == "esc":
		m.isSettingWebhook, m.webhook, m.failure = false, "", ""
	case name != "enter":
		m.webhook, m.failure = termui.EditedInput(m.webhook, key), ""
	case address != "":
		m.busy, m.failure = tools.Notify, ""
		return m, &effect{kind: effectWebhook, host: m.host, id: tools.Notify, address: address}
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

func (m Model) applied(change effect, err error) Model {
	switch {
	case err != nil:
	case change.kind == effectWebhook:
		m.isSettingWebhook, m.webhook, m.message = false, "", "Sent a test message"
	case change.host == tools.Claude && change.id == tools.CopyButton && change.on:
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
