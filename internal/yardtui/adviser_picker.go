package yardtui

import (
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
)

// otherModel is the model step's last row, which opens a field for any
// model id.
const otherModel = "Other…"

const (
	resolveRunningRefusal = "Auto resolve is running; esc stops it first."
	invalidModelMessage   = "A model id has only letters, digits, '.', '-', '_' and ':', and starts with a letter or digit."
	emptyModelMessage     = "Type a model id, or esc to cancel."
)

// startAdviserPicker opens the AI and model picker on the AI the auto
// resolve runs, or the first installed one.
func (m Model) startAdviserPicker() Model {
	hosts := slices.Clone(config.AdviserHosts)
	choice := slices.Index(hosts, m.adviser.Host)
	if !slices.Contains(m.installedHosts, m.adviser.Host) {
		choice = slices.IndexFunc(hosts, func(host string) bool { return slices.Contains(m.installedHosts, host) })
	}
	m.form = form{kind: formAdviser, step: stepHost, options: hosts, choice: max(0, choice)}
	return m
}

// advanceAdviser confirms a step of the picker: the AI, then its model
// (Other… asks for a model id), then the effort, which ends the picker
// with the choice for the loop to save.
func (m Model) advanceAdviser() (Model, *Effect) {
	f := &m.form
	switch f.step {
	case stepHost:
		host := f.options[f.choice]
		if !slices.Contains(m.installedHosts, host) {
			m.message = host + " is not installed; install it or choose another AI."
			return m, nil
		}
		current := config.AdviserDefault(config.AdviserResolve, host).Model
		if m.adviser.Host == host {
			current = m.adviser.Model
		}
		f.adviser.Host, f.options, f.step = host, append(slices.Clone(config.AdviserModels[host]), otherModel), stepModel
		f.choice = slices.Index(f.options, current)
		if f.choice < 0 {
			f.choice, f.input = len(f.options)-1, current
		}
	case stepModel:
		if f.options[f.choice] == otherModel {
			f.step = stepText
			return m, nil
		}
		return m.chooseEffort(f.options[f.choice]), nil
	case stepText:
		model := strings.TrimSpace(f.input)
		switch {
		case model == "":
			m.message = emptyModelMessage
		case !config.ValidAdviserModel(model):
			m.message = invalidModelMessage
		default:
			return m.chooseEffort(model), nil
		}
	case stepEffort:
		f.adviser.Effort = f.options[f.choice]
		return m.finished(Effect{Kind: effectChooseAdviser, Adviser: f.adviser})
	}
	return m, nil
}

// chooseEffort takes model and moves to the effort step, on the effort
// auto resolve runs with, or the default.
func (m Model) chooseEffort(model string) Model {
	f := &m.form
	f.adviser.Model, f.options, f.step = model, slices.Clone(config.AdviserEfforts), stepEffort
	effort := m.adviser.Effort
	if effort == "" {
		effort = config.AdviserDefault(config.AdviserResolve, f.adviser.Host).Effort
	}
	f.choice = max(0, slices.Index(f.options, effort))
	return m
}

// adviserChoices is the picker step's rows, the dim note after a row (an
// AI not installed, the default model or effort) and the rows that cannot
// be chosen.
func (m Model) adviserChoices() (texts []string, notes map[int]string, unavailable map[int]bool) {
	f := m.form
	notes, unavailable = map[int]string{}, map[int]bool{}
	defaults := config.AdviserDefault(config.AdviserResolve, f.adviser.Host)
	for i, option := range f.options {
		switch {
		case f.step == stepHost && !slices.Contains(m.installedHosts, option):
			notes[i], unavailable[i] = "not installed", true
		case f.step == stepModel && option == defaults.Model, f.step == stepEffort && option == defaults.Effort:
			notes[i] = "default"
		}
	}
	return f.options, notes, unavailable
}

// AdviserChosen takes the outcome of the picker's choice: the label of the
// adviser the loop switched to, or the error that kept the one before.
func (m Model) AdviserChosen(adviser preferences.Adviser, label string, err error) (Model, *Effect) {
	if err != nil {
		m.message = "AI and model not saved: " + err.Error()
		return m, nil
	}
	m.adviser, m.adviserLabel, m.adviserProblem = adviser, label, ""
	m.message = "Auto resolve now uses " + label + "."
	return m, nil
}
