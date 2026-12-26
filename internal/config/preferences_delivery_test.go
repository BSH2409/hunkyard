package config

import (
	"io"
	"os"
	"path/filepath"
	"slices"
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
		{name: "intent-personal", raw: `{"preferences_pack_delivery": "intent-personal"}`, want: "intent-personal"},
		{name: "rerank", raw: `{"preferences_pack_delivery": "rerank"}`, want: "rerank"},
		{name: "unset", raw: `{}`},
		{name: "unknown", raw: `{"preferences_pack_delivery": "bm25"}`, wantWarning: `"bm25"`},
		{name: "unknown lists every mode", raw: `{"preferences_pack_delivery": "bm25"}`, wantWarning: "want one of " + strings.Join(PreferencesPackDeliveryModes, ", ")},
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

func TestPreferencesStandingRulesIsGlobalOnly(t *testing.T) {
	homeDir, projectDir := t.TempDir(), t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditConfig(t, filepath.Join(homeDir, ".hunkyard.config.json"), `{"preferences_standing_rules": 20}`)
	writeAuditConfig(t, filepath.Join(projectDir, ".hunkyard.config.json"), `{"preferences_standing_rules": 1}`)
	if got := LoadConfig(projectDir).PreferencesStandingRules; got != 20 {
		t.Fatalf("preferences_standing_rules = %d, want the global 20", got)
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

func TestRestatePromptWordsIsGlobalOnly(t *testing.T) {
	homeDir, projectDir := t.TempDir(), t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditConfig(t, filepath.Join(homeDir, ".hunkyard.config.json"), `{"restate_prompt_words": 40}`)
	writeAuditConfig(t, filepath.Join(projectDir, ".hunkyard.config.json"), `{"restate_prompt_words": 1}`)
	if got := LoadConfig(projectDir).RestatePromptWords; got != 40 {
		t.Fatalf("restate_prompt_words = %d, want the global 40", got)
	}
}

func TestPreferencesPackShadowIsGlobalOnly(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want []string
	}{
		{`{}`, nil},
		{`{"preferences_pack_shadow":["pull"]}`, []string{"pull"}},
		{`{"preferences_pack_shadow":["push"]}`, []string{"push"}},
		{`{"preferences_pack_shadow":["pull","push","pull"]}`, []string{"pull", "push"}},
		{`{"preferences_pack_shadow":["intent","edit-rate","bogus"]}`, []string{"intent", "edit-rate"}},
		{`{"preferences_pack_shadow":["intent-model"]}`, []string{"intent-model"}},
	} {
		homeDir, projectDir := t.TempDir(), t.TempDir()
		testutil.SetHome(t, homeDir)
		writeAuditConfig(t, filepath.Join(homeDir, ".hunkyard.config.json"), tc.raw)
		writeAuditConfig(t, filepath.Join(projectDir, ".hunkyard.config.json"), `{"preferences_pack_shadow":["push","pull"]}`)
		if got := LoadConfig(projectDir).PreferencesPackShadow; !slices.Equal(got, tc.want) {
			t.Fatalf("preferences_pack_shadow = %v, want %v", got, tc.want)
		}
	}
}

func TestPackShadowArmsThatScoreLoggedPromptsWarnWithoutIntentModel(t *testing.T) {
	for _, tc := range []struct {
		modes []string
		warns bool
	}{
		{[]string{"rerank"}, true},
		{[]string{"push", "past-prompts"}, true},
		{[]string{"push", "edit-rate"}, true},
		{[]string{"push", "intent-personal"}, true},
		{[]string{"push", "intent-rerank"}, true},
		{[]string{"intent-model", "rerank", "past-prompts", "intent-personal", "intent-rerank", "edit-rate"}, false},
		{[]string{"push", "missing-step"}, false},
		{[]string{"push", "intent"}, false},
	} {
		old := os.Stderr
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stderr = w
		got := checkedPackShadowModes(tc.modes)
		_ = w.Close()
		os.Stderr = old
		out, _ := io.ReadAll(r)
		if !slices.Equal(got, tc.modes) || strings.Contains(string(out), "without intent-model") != tc.warns {
			t.Fatalf("%v: kept %v, stderr %q", tc.modes, got, out)
		}
	}
}

func TestUnknownPackShadowModeWarningListsEveryMode(t *testing.T) {
	cfg, warned := loadCapturingStderr(t, `{"preferences_pack_shadow":["intent-model","intent-persnal"]}`)
	if !slices.Equal(cfg.PreferencesPackShadow, []string{"intent-model"}) || !strings.Contains(warned, `invalid preferences_pack_shadow mode "intent-persnal"`) {
		t.Fatalf("kept %v, warning %q", cfg.PreferencesPackShadow, warned)
	}
	_, listed, _ := strings.Cut(strings.TrimSpace(warned), "want one of ")
	if !slices.Equal(strings.Split(listed, ", "), PreferencesPackShadowModes) {
		t.Fatalf("warning lists %q, want %v", listed, PreferencesPackShadowModes)
	}
}
