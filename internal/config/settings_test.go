package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// settingsHome is an empty home without a CLI on PATH and without the
// variables that override settings.
func settingsHome(t *testing.T, global string) (home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	for _, setting := range settings {
		if setting.environment != "" {
			t.Setenv(setting.environment, "")
			_ = os.Unsetenv(setting.environment)
		}
	}
	if global != "" {
		if err := os.WriteFile(GlobalConfigPath(), []byte(global), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func settingValue(t *testing.T, projectDir, key string) SettingValue {
	t.Helper()
	values, err := ReadSettings(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(values, func(v SettingValue) bool { return v.Key == key })
	if i < 0 {
		t.Fatalf("no setting %q", key)
	}
	return values[i]
}

func configKeys(of reflect.Type, prefix string) []string {
	keys := []string{}
	for i := range of.NumField() {
		field := of.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if field.Type.Kind() == reflect.Struct {
			keys = append(keys, configKeys(field.Type, prefix+name+".")...)
			continue
		}
		keys = append(keys, prefix+name)
	}
	return keys
}

func TestEveryConfigKeyIsASettingOrFileOnly(t *testing.T) {
	described := []string{}
	for _, setting := range settings {
		described = append(described, setting.Key)
		if setting.Label == "" || setting.Help == "" || setting.Group == "" || setting.Kind == "" {
			t.Errorf("%s has no label, help, group or kind", setting.Key)
		}
		if (setting.environment == "") != (setting.fromEnv == nil) {
			t.Errorf("%s names a variable without reading it, or reads one without a name", setting.Key)
		}
	}
	for _, only := range FileOnlySettings {
		described = append(described, only.Key)
	}
	keys := configKeys(reflect.TypeFor[Config](), "")
	slices.Sort(described)
	slices.Sort(keys)
	if !slices.Equal(described, keys) {
		t.Errorf("settings and file-only keys\n%v\nwant every config key once\n%v", described, keys)
	}
}

func TestSettingDefaultsMatchTheConfig(t *testing.T) {
	settingsHome(t, "")
	loaded := LoadConfig(t.TempDir())
	for key, want := range map[string]string{
		"host":               loaded.Host,
		"ignore_patterns":    strings.Join(loaded.IgnorePatterns, ", "),
		"author":             loaded.Author,
		"cleanup_on_approve": map[bool]string{true: "on", false: "off"}[loaded.CleanupOnApproveEnabled()],
	} {
		if got := settingValue(t, t.TempDir(), key); got.Value != want || got.Source != FromDefault || got.IsSet {
			t.Errorf("%s = %q from %s, want the default %q", key, got.Value, got.Source, want)
		}
	}
}

func TestSaveAndResetSetting(t *testing.T) {
	const others = `{"future_key": {"a": 1}, "preferences_adviser": {"future": true}, "live_cookie": "secret"}`
	tests := []struct{ key, text, stored, value string }{
		{"no_open", "off", `true`, "off"},
		{"no_open", "on", `false`, "on"},
		{"cleanup_on_approve", "off", `false`, "off"},
		{"port", "3000", `3000`, "3000"},
		{"idle_pause_minutes", "0", `0`, "0"},
		{"host", "127.0.0.1", `"127.0.0.1"`, "127.0.0.1"},
		{"author", " Asha ", `"Asha"`, "Asha"},
		{"ignore_patterns", "*.lock,, dist/ ", `["*.lock","dist/"]`, "*.lock, dist/"},
		{"preferences_maintenance.polish.interval", "12h", `"12h"`, "12h"},
		{"preferences_adviser.polish.effort", "low", `"low"`, "low"},
		{"preferences_adviser.model", "my-model", `"my-model"`, "my-model"},
	}
	for _, tc := range tests {
		t.Run(tc.key+"="+tc.text, func(t *testing.T) {
			settingsHome(t, others)
			if err := SaveSetting(tc.key, tc.text); err != nil {
				t.Fatal(err)
			}
			object, err := readConfigObject(GlobalConfigPath())
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := lookup(object, tc.key)
			compact := strings.Join(strings.Fields(string(raw)), "")
			if compact != tc.stored {
				t.Errorf("stored %s, want %s", compact, tc.stored)
			}
			if got := settingValue(t, t.TempDir(), tc.key); got.Value != tc.value || got.Source != FromGlobal || !got.IsSet || got.Problem != "" {
				t.Errorf("read %+v, want %q from the global file", got, tc.value)
			}
			if err := ResetSetting(tc.key); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(GlobalConfigPath())
			if err != nil {
				t.Fatal(err)
			}
			var got, want any
			_, _ = json.Unmarshal(data, &got), json.Unmarshal([]byte(others), &want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("after a reset the file is %s, want the other keys as they were", data)
			}
		})
	}
}

func TestChoosingOffRemovesTheKey(t *testing.T) {
	for _, key := range []string{"preferences_maintenance.host", "review_suggestions"} {
		settingsHome(t, `{"preferences_maintenance": {"host": "claude"}, "review_suggestions": "show"}`)
		if err := SaveSetting(key, "off"); err != nil {
			t.Fatal(err)
		}
		if got := settingValue(t, t.TempDir(), key); got.IsSet || got.Value != "off" {
			t.Errorf("%s = %+v, want no key and off", key, got)
		}
	}
}

func TestSaveSettingRefuses(t *testing.T) {
	for key, texts := range map[string][]string{
		"port":                      {"abc", "0", "70000", "80.5"},
		"host":                      {"http://x", "0.0.0.0:5000", "1.2.3"},
		"no_open":                   {"yes"},
		"stale_review_days":         {"0"},
		"default_markdown_view":     {"preview"},
		"plan_approve_mode":         {"root"},
		"public_url":                {"ftp://x"},
		"output":                    {"reviews"},
		"live_cdp_url":              {"9222"},
		"preferences_adviser.model": {"--help"},
		"preferences_maintenance.polish.interval": {"soon"},
		"no_such_key": {"1"},
	} {
		for _, text := range texts {
			settingsHome(t, "")
			if err := SaveSetting(key, text); err == nil {
				t.Errorf("%s took %q", key, text)
			}
			if _, err := os.Stat(GlobalConfigPath()); err == nil {
				t.Errorf("refusing %q for %s wrote a config", text, key)
			}
		}
	}
}

func TestSettingsLeaveAnUnreadableFileAlone(t *testing.T) {
	const broken = `{"port": 3000,`
	settingsHome(t, broken)
	if _, err := ReadSettings(t.TempDir()); err == nil || !strings.Contains(err.Error(), GlobalConfigPath()) {
		t.Errorf("reading a broken file: %v, want an error naming it", err)
	}
	if err := SaveSetting("port", "4000"); err == nil {
		t.Error("saved into a file that is not JSON")
	}
	if err := ResetSetting("port"); err == nil {
		t.Error("reset a key of a file that is not JSON")
	}
	if data, _ := os.ReadFile(GlobalConfigPath()); string(data) != broken {
		t.Errorf("the broken file became %q", data)
	}
}

func TestOneBadValueIsThatSettingsProblem(t *testing.T) {
	settingsHome(t, `{"port": "abc", "stale_review_days": 0, "default_markdown_view": "both", "preferences_adviser": "claude", "author": "Asha"}`)
	for _, key := range []string{"port", "stale_review_days", "default_markdown_view"} {
		if got := settingValue(t, t.TempDir(), key); got.Problem == "" || got.Value != got.Default || !got.IsSet {
			t.Errorf("%s = %+v, want a problem and the default", key, got)
		}
	}
	if got := settingValue(t, t.TempDir(), "author"); got.Value != "Asha" || got.Problem != "" {
		t.Errorf("author = %+v", got)
	}
	if err := ResetSetting("port"); err != nil {
		t.Fatal(err)
	}
	if got := settingValue(t, t.TempDir(), "port"); got.Problem != "" || got.IsSet {
		t.Errorf("after a reset port = %+v", got)
	}
	if err := SaveSetting("preferences_adviser.effort", "low"); err == nil {
		t.Error("replaced a value that is not an object")
	}
}

func TestSettingSources(t *testing.T) {
	settingsHome(t, `{"port": 3000, "ignore_patterns": ["*.lock"], "telemetry": true, "host": "127.0.0.1"}`)
	project := t.TempDir()
	file := `{"port": 4000, "ignore_patterns": ["dist/"], "telemetry": false, "host": "10.0.0.1", "quiet": true}`
	if err := os.WriteFile(filepath.Join(project, ".hunkyard.config.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := settingValue(t, project, "port"); got.Value != "4000" || got.Source != FromProject || got.Global != "3000" || !got.IsOverridden() {
		t.Errorf("port = %+v, want the project's", got)
	}
	if got := settingValue(t, project, "ignore_patterns"); got.Value != "*.lock" || got.Added != "dist/" || got.IsOverridden() {
		t.Errorf("ignore_patterns = %+v, want both lists", got)
	}
	for key, want := range map[string]string{"telemetry": "on", "host": "127.0.0.1"} {
		if got := settingValue(t, project, key); got.Value != want || got.Source != FromGlobal {
			t.Errorf("%s = %+v, want the global value: a project cannot set it", key, got)
		}
	}
	for variable, tc := range map[string]struct{ key, set, want string }{
		"HUNKYARD_PORT":                 {"port", "6000", "6000"},
		"HUNKYARD_HOST":                 {"host", "::1", "::1"},
		"HUNKYARD_TELEMETRY":            {"telemetry", "0", "off"},
		"HUNKYARD_NO_UPDATE_CHECK":      {"no_update_check", "1", "off"},
		"HUNKYARD_NO_INTEGRATION_CHECK": {"no_integration_check", "1", "off"},
		"HUNKYARD_PREFERENCES_DELIVERY": {"preferences_delivery", "classic", "classic"},
	} {
		t.Setenv(variable, tc.set)
		if got := settingValue(t, project, tc.key); got.Value != tc.want || got.Source != FromEnvironment || got.Environment != variable {
			t.Errorf("%s=%s gives %+v, want %q from the environment", variable, tc.set, got, tc.want)
		}
	}
	t.Setenv("HUNKYARD_PORT", "abc")
	if got := settingValue(t, project, "port"); got.Source != FromProject {
		t.Errorf("an unusable variable won: %+v", got)
	}
}

func TestChangingTheAIDropsTheOtherOnesModels(t *testing.T) {
	const claude = `{"preferences_adviser": {"host": "claude", "model": "claude-opus-5-5", "effort": "low", "polish": {"model": "claude-opus-5-5"}}, "preferences_maintenance": {"host": "claude", "model": "claude-haiku-5-5"}}`
	settingsHome(t, claude)
	for _, key := range []string{"preferences_adviser.host", "preferences_maintenance.host"} {
		if err := SaveSetting(key, "claude"); err != nil {
			t.Fatal(err)
		}
	}
	if got := settingValue(t, t.TempDir(), "preferences_adviser.model"); got.Value != "claude-opus-5-5" {
		t.Errorf("choosing the same AI changed the model to %q", got.Value)
	}
	for _, key := range []string{"preferences_adviser.host", "preferences_maintenance.host"} {
		if err := SaveSetting(key, "codex"); err != nil {
			t.Fatal(err)
		}
	}
	for key, want := range map[string]string{
		"preferences_adviser.model":        "gpt-6.2-sol",
		"preferences_adviser.polish.model": "gpt-6.2-sol",
		"preferences_adviser.effort":       "low",
		"preferences_maintenance.model":    "gpt-6.1-sol",
	} {
		if got := settingValue(t, t.TempDir(), key); got.Value != want {
			t.Errorf("%s = %q on Codex, want %q", key, got.Value, want)
		}
	}
}
