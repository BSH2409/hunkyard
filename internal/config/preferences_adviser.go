package config

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

// PreferencesAdviser chooses the model CLI the Preference Yard runs: Host,
// Model and Effort for auto resolve, and Polish for the Polish action,
// which runs on the same host. A model or effort left empty takes its job's
// default for the host. Global-only, like preferences_maintenance: a
// repository must not choose which model runs, or at what cost.
type PreferencesAdviser struct {
	Host   string       `json:"host,omitempty"`
	Model  string       `json:"model,omitempty"`
	Effort string       `json:"effort,omitempty"`
	Polish AdviserModel `json:"polish,omitzero"`
}

// AdviserModel is a model and an effort.
type AdviserModel struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// AdviserJob is what the Yard runs a model for.
type AdviserJob string

const (
	// AdviserResolve is auto resolve: one small decision per inbox item,
	// which the user watches.
	AdviserResolve AdviserJob = "resolve"
	// AdviserPolish reviews the rules of a whole scope.
	AdviserPolish AdviserJob = "polish"
)

var (
	// AdviserHosts are the CLIs the Yard can run, in the order an unset
	// host is chosen from those installed.
	AdviserHosts = []string{"claude", "codex"}
	// AdviserModels are the models the Yard's picker offers for each host;
	// the setting may name any other model id.
	AdviserModels = map[string][]string{
		"claude": {"claude-haiku-5-5", "claude-sonnet-5-5", "claude-opus-5-5", "claude-fable-5-2"},
		"codex":  {"gpt-6.2-sol", "gpt-6.1-sol"},
	}
	// AdviserEfforts are the efforts the setting accepts.
	AdviserEfforts = []string{"low", "medium", "high"}

	adviserDefaults = map[AdviserJob]map[string]AdviserModel{
		AdviserResolve: {"claude": {"claude-sonnet-5-5", "medium"}, "codex": {"gpt-6.2-sol", "medium"}},
		AdviserPolish:  {"claude": {"claude-opus-5-5", "high"}, "codex": {"gpt-6.2-sol", "high"}},
	}
)

// AdviserDefault is job's model and effort on host when the setting names
// none.
func AdviserDefault(job AdviserJob, host string) AdviserModel {
	return adviserDefaults[job][host]
}

// For is the model and effort job runs with on host: the setting's own
// choice for job, and job's default for what it leaves empty.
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

// Switched is p with host, model and effort as its auto-resolve part. The
// polish part stays, except a polish model when the host changes, since it
// names a model of the other CLI.
func (p PreferencesAdviser) Switched(host, model, effort string) PreferencesAdviser {
	if p.Host != host {
		p.Polish.Model = ""
	}
	p.Host, p.Model, p.Effort = host, model, effort
	return p
}

// ValidAdviserModel reports whether model can be a model id: letters,
// digits, '.', '-', '_' and ':', starting with a letter or digit, so the
// CLI never reads it as an option.
func ValidAdviserModel(model string) bool {
	for i, r := range model {
		alphanumeric := 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9'
		if !alphanumeric && (i == 0 || !strings.ContainsRune(".-_:", r)) {
			return false
		}
	}
	return model != ""
}

// checkedAdviser is p with what it cannot use dropped, warning on stderr
// for each: an unknown host drops the whole setting, a bad model or effort
// only itself, so its default applies.
func checkedAdviser(p PreferencesAdviser, path string) PreferencesAdviser {
	if p == (PreferencesAdviser{}) {
		return p
	}
	if !slices.Contains(AdviserHosts, p.Host) && p.Host != "" {
		fmt.Fprintf(os.Stderr, "Warning: unknown preferences_adviser.host %q in %s (want \"claude\" or \"codex\"); ignoring preferences_adviser\n", p.Host, path)
		return PreferencesAdviser{}
	}
	checkModel := func(key string, model *string) {
		if *model != "" && !ValidAdviserModel(*model) {
			fmt.Fprintf(os.Stderr, "Warning: invalid preferences_adviser.%s %q in %s (letters, digits, '.', '-', '_' and ':' only); using the default\n", key, *model, path)
			*model = ""
		}
	}
	checkEffort := func(key string, effort *string) {
		if *effort != "" && !slices.Contains(AdviserEfforts, *effort) {
			fmt.Fprintf(os.Stderr, "Warning: invalid preferences_adviser.%s %q in %s (want \"low\", \"medium\" or \"high\"); using the default\n", key, *effort, path)
			*effort = ""
		}
	}
	checkModel("model", &p.Model)
	checkEffort("effort", &p.Effort)
	checkModel("polish.model", &p.Polish.Model)
	checkEffort("polish.effort", &p.Polish.Effort)
	return p
}

// SavePreferencesAdviser writes host, model and effort as the auto-resolve
// part of preferences_adviser in the global config, keeping every other
// key, as Switched does.
func SavePreferencesAdviser(host, model, effort string) error {
	switch {
	case !slices.Contains(AdviserHosts, host):
		return fmt.Errorf("unknown AI %q; choose claude or codex", host)
	case !ValidAdviserModel(model):
		return fmt.Errorf("invalid model id %q; use letters, digits, '.', '-', '_' and ':'", model)
	case !slices.Contains(AdviserEfforts, effort):
		return fmt.Errorf("invalid effort %q; choose low, medium or high", effort)
	}
	return SaveGlobalConfig(func(m map[string]json.RawMessage) error {
		var setting PreferencesAdviser
		// A setting the file cannot hold is replaced whole.
		if json.Unmarshal(m["preferences_adviser"], &setting) != nil {
			setting = PreferencesAdviser{}
		}
		data, err := json.Marshal(setting.Switched(host, model, effort))
		if err != nil {
			return err
		}
		m["preferences_adviser"] = data
		return nil
	})
}
