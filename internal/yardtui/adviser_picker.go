package yardtui

import (
	"cmp"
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

// adviserUse is a row of the picker's first step: the jobs a choice is
// for, the picker's title once chosen and how the footer names them.
type adviserUse struct {
	use        config.AdviserUse
	row, title string
	jobs       []config.AdviserJob
	nowUse     string
}

// adviserUses are the picker's first step, both jobs first.
var adviserUses = []adviserUse{
	{config.AdviserForBoth, "Auto resolve and Polish", "AI and model for auto resolve and Polish", []config.AdviserJob{config.AdviserResolve, config.AdviserPolish}, "Auto resolve and Polish now use "},
	{config.AdviserForResolve, "Auto resolve only", "AI and model for auto resolve", []config.AdviserJob{config.AdviserResolve}, "Auto resolve now uses "},
	{config.AdviserForPolish, "Polish only", "Model for Polish on ", []config.AdviserJob{config.AdviserPolish}, "Polish now uses "},
}

// jobWords names a job in a default mark.
var jobWords = map[config.AdviserJob]string{config.AdviserResolve: "auto resolve", config.AdviserPolish: "polish"}

const noPolishAdviserMessage = "Polish has no AI to run on yet; choose Auto resolve and Polish."

func adviserUseIndex(use config.AdviserUse) int {
	return slices.IndexFunc(adviserUses, func(u adviserUse) bool { return u.use == use })
}

// adviserTitle is the picker's title: which jobs the choice is for once
// chosen, and for Polish alone the AI it runs on, which it cannot change.
func (f form) adviserTitle() string {
	index := adviserUseIndex(f.adviserFor)
	switch {
	case f.step == stepUse || index < 0:
		return formTitles[formAdviser]
	case f.adviserFor == config.AdviserForPolish:
		return adviserUses[index].title + f.adviser.Host
	}
	return adviserUses[index].title
}

// startAdviserPicker opens the AI and model picker on its first step, the
// jobs the choice is for, with both selected.
func (m Model) startAdviserPicker() Model {
	rows := []string{}
	for _, u := range adviserUses {
		rows = append(rows, u.row)
	}
	m.form = form{kind: formAdviser, step: stepUse, options: rows}
	return m
}

// jobAdviser is the adviser the picker's first job runs now: auto resolve's
// unless the choice is for Polish alone.
func (m Model) jobAdviser() (config.AdviserJob, preferences.Adviser) {
	if m.form.adviserFor == config.AdviserForPolish {
		return config.AdviserPolish, m.polishAdviser
	}
	return config.AdviserResolve, m.adviser
}

// advanceAdviser confirms a step of the picker: the jobs, the AI (skipped
// for Polish alone, which runs on auto resolve's), its model (Other… asks
// for a model id), then the effort, which ends the picker with the choice
// for the loop to save.
func (m Model) advanceAdviser() (Model, *Effect) {
	f := &m.form
	switch f.step {
	case stepUse:
		f.adviserFor = adviserUses[f.choice].use
		if f.adviserFor == config.AdviserForPolish {
			if m.polishAdviser.Host == "" {
				m.message, f.adviserFor = noPolishAdviserMessage, ""
				return m, nil
			}
			return m.chooseModel(m.polishAdviser.Host), nil
		}
		hosts := slices.Clone(config.AdviserHosts)
		choice := slices.Index(hosts, m.adviser.Host)
		if !slices.Contains(m.installedHosts, m.adviser.Host) {
			choice = slices.IndexFunc(hosts, func(host string) bool { return slices.Contains(m.installedHosts, host) })
		}
		f.options, f.choice, f.step = hosts, max(0, choice), stepHost
	case stepHost:
		host := f.options[f.choice]
		if !slices.Contains(m.installedHosts, host) {
			m.message = host + " is not installed; install it or choose another AI."
			return m, nil
		}
		return m.chooseModel(host), nil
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
		return m.finished(Effect{Kind: effectChooseAdviser, Adviser: f.adviser, AdviserFor: f.adviserFor})
	}
	return m, nil
}

// chooseModel takes host and moves to the model step, on the model the
// job runs on host, or its default there.
func (m Model) chooseModel(host string) Model {
	job, current := m.jobAdviser()
	model := config.AdviserDefault(job, host).Model
	if current.Host == host {
		model = current.Model
	}
	f := &m.form
	f.adviser.Host, f.options, f.step = host, append(slices.Clone(config.AdviserModels[host]), otherModel), stepModel
	f.choice = slices.Index(f.options, model)
	if f.choice < 0 {
		f.choice, f.input = len(f.options)-1, model
	}
	return m
}

// chooseEffort takes model and moves to the effort step, on the effort the
// job runs with, or its default.
func (m Model) chooseEffort(model string) Model {
	job, current := m.jobAdviser()
	f := &m.form
	f.adviser.Model, f.options, f.step = model, slices.Clone(config.AdviserEfforts), stepEffort
	effort := cmp.Or(current.Effort, config.AdviserDefault(job, f.adviser.Host).Effort)
	f.choice = max(0, slices.Index(f.options, effort))
	return m
}

// adviserChoices is the picker step's rows, the dim note after a row and
// the rows that cannot be chosen: Polish alone without an AI, an AI not
// installed. A model or effort that is the default of every job the choice
// is for is marked default; one that is the default of one of the two is
// marked as that job's.
func (m Model) adviserChoices() (texts []string, notes map[int]string, unavailable map[int]bool) {
	f := m.form
	notes, unavailable = map[int]string{}, map[int]bool{}
	jobs := []config.AdviserJob{}
	if index := adviserUseIndex(f.adviserFor); index >= 0 {
		jobs = adviserUses[index].jobs
	}
	for i, option := range f.options {
		switch f.step {
		case stepUse:
			if adviserUses[i].use == config.AdviserForPolish && m.polishAdviser.Host == "" {
				notes[i], unavailable[i] = "no AI yet", true
			}
		case stepHost:
			if !slices.Contains(m.installedHosts, option) {
				notes[i], unavailable[i] = "not installed", true
			}
		case stepModel, stepEffort:
			notes[i] = defaultMark(jobs, f.step, f.adviser.Host, option)
		}
	}
	return f.options, notes, unavailable
}

func defaultMark(jobs []config.AdviserJob, step formStep, host, option string) string {
	defaultFor := []config.AdviserJob{}
	for _, job := range jobs {
		defaults := config.AdviserDefault(job, host)
		if step == stepModel && defaults.Model == option || step == stepEffort && defaults.Effort == option {
			defaultFor = append(defaultFor, job)
		}
	}
	switch {
	case len(defaultFor) == 0:
		return ""
	case len(defaultFor) == len(jobs):
		return "default"
	}
	return "default for " + jobWords[defaultFor[0]]
}

// AdviserChosen takes the outcome of the picker's choice for use: the
// advisers auto resolve and Polish run after the switch, or the error that
// kept the ones before. The footer names what changed, and Polish too when
// a choice for auto resolve alone moved it to another AI.
func (m Model) AdviserChosen(use config.AdviserUse, resolve, polish preferences.Adviser, err error) (Model, *Effect) {
	if err != nil {
		m.message = "AI and model not saved: " + err.Error()
		return m, nil
	}
	polishBefore := m.polishAdviser
	if resolve != (preferences.Adviser{}) {
		m.adviser, m.adviserLabel, m.adviserProblem = resolve, resolve.Label(), ""
	}
	if polish != (preferences.Adviser{}) {
		m.polishAdviser, m.polishAdviserLabel = polish, polish.Label()
	}
	label := m.adviserLabel
	if use == config.AdviserForPolish {
		label = m.polishAdviserLabel
	}
	m.message = adviserUses[max(0, adviserUseIndex(use))].nowUse + label + "."
	if use == config.AdviserForResolve && polishBefore != m.polishAdviser {
		m.message = strings.TrimSuffix(m.message, ".") + "; Polish uses " + m.polishAdviserLabel + "."
	}
	return m, nil
}
