package config

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

type PreferencesAdviser struct {
	Host   string       `json:"host,omitempty"`
	Model  string       `json:"model,omitempty"`
	Effort string       `json:"effort,omitempty"`
	Polish AdviserModel `json:"polish,omitzero"`
}

type AdviserModel struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

type AdviserJob string

const (
	AdviserResolve AdviserJob = "resolve"
	AdviserPolish  AdviserJob = "polish"
)

var (
	// In the order an unset host is chosen from those installed.
	AdviserHosts  = []string{"claude", "codex"}
	AdviserModels = map[string][]string{
		"claude": {"claude-haiku-5-5", "claude-sonnet-5-5", "claude-sonnet-5-6", "claude-opus-5-5", "claude-opus-5-6", "claude-fable-5-2"},
		"codex":  {"gpt-6.2-sol", "gpt-6.1-sol"},
	}
	// ModelNotes say what a model is for, by its name.
	ModelNotes     = map[string]string{}
	AdviserEfforts = []string{"low", "medium", "high"}

	adviserDefaults = map[AdviserJob]map[string]AdviserModel{
		AdviserResolve: {"claude": {"claude-sonnet-5-5", "medium"}, "codex": {"gpt-6.2-sol", "medium"}},
		AdviserPolish:  {"claude": {"claude-opus-5-5", "high"}, "codex": {"gpt-6.2-sol", "high"}},
	}
)

func AdviserDefault(job AdviserJob, host string) AdviserModel {
	return adviserDefaults[job][host]
}

func (p PreferencesAdviser) For(job AdviserJob, host string) AdviserModel {
	chosen := AdviserModel{Model: p.Model, Effort: p.Effort}
	if job == AdviserPolish {
		chosen = p.Polish
	}
	defaults := AdviserDefault(job, host)
	if chosen.Model == "" {
		chosen.Model = defaults.Model
	}
	if chosen.Effort == "" {
		chosen.Effort = defaults.Effort
	}
	return chosen
}

type AdviserUse string

const (
	AdviserForBoth    AdviserUse = "both"
	AdviserForResolve AdviserUse = "resolve"
	AdviserForPolish  AdviserUse = "polish"
)

// Auto resolve alone keeps the polish part, except a polish model when the host
// changes, since it names a model of the other CLI. Polish alone sets only the
// polish part: the jobs share one host, which it leaves as it is.
func (p PreferencesAdviser) Switched(use AdviserUse, host, model, effort string) PreferencesAdviser {
	switch use {
	case AdviserForPolish:
		p.Polish = AdviserModel{Model: model, Effort: effort}
	case AdviserForBoth:
		p.Host, p.Model, p.Effort = host, model, effort
		p.Polish = AdviserModel{Model: model, Effort: effort}
	default:
		if p.Host != host {
			p.Polish.Model = ""
		}
		p.Host, p.Model, p.Effort = host, model, effort
	}
	return p
}

// Starts with a letter or digit, so the CLI never reads it as an option.
func ValidAdviserModel(model string) bool {
	for i, r := range model {
		alphanumeric := 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9'
		if !alphanumeric && (i == 0 || !strings.ContainsRune(".-_:", r)) {
			return false
		}
	}
	return model != ""
}

// dropInvalidModel warns about a model id that the CLI could misread, and clears it.
func dropInvalidModel(key string, model *string, path string) {
	if *model != "" && !ValidAdviserModel(*model) {
		warnf("invalid %s %q in %s (letters, digits, '.', '-', '_' and ':' only); using the default", key, *model, path)
		*model = ""
	}
}

func checkedAdviser(p PreferencesAdviser, path string) PreferencesAdviser {
	if p == (PreferencesAdviser{}) {
		return p
	}
	if !slices.Contains(AdviserHosts, p.Host) && p.Host != "" {
		warnf("unknown preferences_adviser.host %q in %s (want \"claude\" or \"codex\"); ignoring preferences_adviser", p.Host, path)
		return PreferencesAdviser{}
	}
	checkEffort := func(key string, effort *string) {
		if *effort != "" && !slices.Contains(AdviserEfforts, *effort) {
			warnf("invalid preferences_adviser.%s %q in %s (want \"low\", \"medium\" or \"high\"); using the default", key, *effort, path)
			*effort = ""
		}
	}
	dropInvalidModel("preferences_adviser.model", &p.Model, path)
	checkEffort("effort", &p.Effort)
	dropInvalidModel("preferences_adviser.polish.model", &p.Polish.Model, path)
	checkEffort("polish.effort", &p.Polish.Effort)
	return p
}

func SavePreferencesAdviser(use AdviserUse, host, model, effort string) error {
	switch {
	case !slices.Contains([]AdviserUse{AdviserForBoth, AdviserForResolve, AdviserForPolish}, use):
		return fmt.Errorf("unknown use %q; choose both, resolve or polish", use)
	case !slices.Contains(AdviserHosts, host):
		return fmt.Errorf("unknown AI %q; choose claude or codex", host)
	case !ValidAdviserModel(model):
		return fmt.Errorf("invalid model id %q; use letters, digits, '.', '-', '_' and ':'", model)
	case !slices.Contains(AdviserEfforts, effort):
		return fmt.Errorf("invalid effort %q; choose low, medium or high", effort)
	}
	return SaveGlobalConfig(func(m map[string]json.RawMessage) error {
		var setting PreferencesAdviser
		if json.Unmarshal(m["preferences_adviser"], &setting) != nil {
			setting = PreferencesAdviser{}
		}
		if use == AdviserForPolish && setting.Host != "" && setting.Host != host {
			return fmt.Errorf("polish runs on %s, the AI auto resolve uses; choose both jobs to change it", setting.Host)
		}
		data, err := json.Marshal(setting.Switched(use, host, model, effort))
		if err != nil {
			return err
		}
		m["preferences_adviser"] = data
		return nil
	})
}

func installedAdviser() string {
	for _, host := range AdviserHosts {
		if _, err := exec.LookPath(host); err == nil {
			return host
		}
	}
	return ""
}
