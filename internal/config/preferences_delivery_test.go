package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestPreferencesDeliveryValidation(t *testing.T) {
	tests := []struct {
		name, raw, want, wantWarning string
	}{
		{name: "ranked", raw: `{"preferences_delivery": "ranked"}`, want: "ranked"},
		{name: "classic", raw: `{"preferences_delivery": "classic"}`, want: "classic"},
		{name: "unset", raw: `{}`},
		{name: "unknown", raw: `{"preferences_delivery": "fast"}`, wantWarning: `invalid preferences_delivery "fast"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, warned := loadCapturingStderr(t, tc.raw)
			if cfg.PreferencesDelivery != tc.want {
				t.Errorf("preferences_delivery = %q, want %q", cfg.PreferencesDelivery, tc.want)
			}
			if tc.wantWarning == "" && warned != "" || !strings.Contains(warned, tc.wantWarning) {
				t.Errorf("warning = %q, want %q", warned, tc.wantWarning)
			}
			if tc.wantWarning != "" && !strings.Contains(warned, ".hunkyard.config.json") {
				t.Errorf("warning %q does not name the file", warned)
			}
		})
	}
}

func TestPreferencesDeliveryIsGlobalOnly(t *testing.T) {
	for _, tc := range []struct{ name, global, want string }{
		{name: "project cannot override", global: `{"preferences_delivery": "classic"}`, want: "classic"},
		{name: "project cannot set", global: `{}`, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homeDir, projectDir := t.TempDir(), t.TempDir()
			testutil.SetHome(t, homeDir)
			writeAuditConfig(t, filepath.Join(homeDir, ".hunkyard.config.json"), tc.global)
			writeAuditConfig(t, filepath.Join(projectDir, ".hunkyard.config.json"), `{"preferences_delivery": "ranked"}`)
			if got := LoadConfig(projectDir).PreferencesDelivery; got != tc.want {
				t.Fatalf("preferences_delivery = %q, want the global %q", got, tc.want)
			}
		})
	}
}

func TestRuleLearningIsOnlySwitchedOnGlobally(t *testing.T) {
	for _, tc := range []struct {
		name, global, project string
		want                  bool
	}{
		{name: "unset", global: `{}`, project: `{}`},
		{name: "global", global: `{"preferences_rule_learning": true}`, project: `{"preferences_rule_learning": false}`, want: true},
		{name: "project only", global: `{}`, project: `{"preferences_rule_learning": true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homeDir, projectDir := t.TempDir(), t.TempDir()
			testutil.SetHome(t, homeDir)
			writeAuditConfig(t, filepath.Join(homeDir, ".hunkyard.config.json"), tc.global)
			writeAuditConfig(t, filepath.Join(projectDir, ".hunkyard.config.json"), tc.project)
			if got := LoadConfig(projectDir).RuleLearningEnabled(); got != tc.want {
				t.Fatalf("rule learning = %v, want %v", got, tc.want)
			}
		})
	}
}
