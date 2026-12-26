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

func TestPreferencesPackDelivery(t *testing.T) {
	for _, tc := range []struct{ name, raw, want, wantWarning string }{
		{name: "pull", raw: `{"preferences_pack_delivery": "pull"}`, want: "pull"},
		{name: "push", raw: `{"preferences_pack_delivery": "push"}`, want: "push"},
		{name: "unset", raw: `{}`},
		{name: "unknown", raw: `{"preferences_pack_delivery": "bm25"}`, wantWarning: `invalid preferences_pack_delivery "bm25"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, warned := loadCapturingStderr(t, tc.raw)
			if cfg.PreferencesPackDelivery != tc.want || tc.wantWarning == "" && warned != "" || !strings.Contains(warned, tc.wantWarning) {
				t.Errorf("preferences_pack_delivery = %q, warning %q", cfg.PreferencesPackDelivery, warned)
			}
		})
	}
	homeDir, projectDir := t.TempDir(), t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditConfig(t, filepath.Join(homeDir, ".hunkyard.config.json"), `{"preferences_pack_delivery": "push"}`)
	writeAuditConfig(t, filepath.Join(projectDir, ".hunkyard.config.json"), `{"preferences_pack_delivery": "pull"}`)
	if got := LoadConfig(projectDir).PreferencesPackDelivery; got != "push" {
		t.Fatalf("project config changed preferences_pack_delivery to %q", got)
	}
}

func TestRestatePromptWordsIsGlobalOnly(t *testing.T) {
	homeDir, projectDir := t.TempDir(), t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditConfig(t, filepath.Join(homeDir, ".hunkyard.config.json"), `{"restate_prompt_words": 40}`)
	writeAuditConfig(t, filepath.Join(projectDir, ".hunkyard.config.json"), `{"restate_prompt_words": 1}`)
	if got := LoadConfig(projectDir).RestatePromptWords; got != 40 {
		t.Fatalf("restate_prompt_words = %d, want the global 40", got)
	}
}

func TestReviewSuggestionsIsGlobalOnly(t *testing.T) {
	for raw, want := range map[string]string{"show": "show", "record": "record", "always": ""} {
		homeDir, projectDir := t.TempDir(), t.TempDir()
		testutil.SetHome(t, homeDir)
		writeAuditConfig(t, filepath.Join(homeDir, ".hunkyard.config.json"), `{"review_suggestions": "`+raw+`"}`)
		writeAuditConfig(t, filepath.Join(projectDir, ".hunkyard.config.json"), `{"review_suggestions": "show"}`)
		if got := LoadConfig(projectDir).ReviewSuggestions; got != want {
			t.Errorf("review_suggestions %q = %q, want %q", raw, got, want)
		}
	}
}
