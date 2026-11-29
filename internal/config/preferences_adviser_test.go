package config

import (
	"cmp"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

// loadCapturingStderr loads raw as a config file and returns what it
// warned on stderr.
func loadCapturingStderr(t *testing.T, raw string) (Config, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".hunkyard.config.json")
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	cfg, _, loadErr := LoadConfigFile(path)
	_ = w.Close()
	os.Stderr = old
	warned, _ := io.ReadAll(r)
	if loadErr != nil {
		t.Fatalf("LoadConfigFile: %v", loadErr)
	}
	return cfg, string(warned)
}

func TestLoadPreferencesAdviser(t *testing.T) {
	tests := []struct {
		name        string
		raw         string
		want        PreferencesAdviser
		wantWarning string
	}{
		{name: "unset", raw: `{}`},
		{
			name: "every field",
			raw:  `{"preferences_adviser": {"host": "codex", "model": "gpt-6.1-sol", "effort": "low", "polish": {"model": "gpt-6.2-sol", "effort": "medium"}}}`,
			want: PreferencesAdviser{Host: "codex", Model: "gpt-6.1-sol", Effort: "low", Polish: AdviserModel{Model: "gpt-6.2-sol", Effort: "medium"}},
		},
		{name: "host only", raw: `{"preferences_adviser": {"host": "claude"}}`, want: PreferencesAdviser{Host: "claude"}},
		{name: "a model id outside the known list", raw: `{"preferences_adviser": {"host": "claude", "model": "claude-next:beta_2"}}`, want: PreferencesAdviser{Host: "claude", Model: "claude-next:beta_2"}},
		{
			name:        "unknown host drops the setting",
			raw:         `{"preferences_adviser": {"host": "gemini", "model": "g", "effort": "low"}}`,
			wantWarning: `unknown preferences_adviser.host "gemini"`,
		},
		{
			name:        "bad effort takes the default",
			raw:         `{"preferences_adviser": {"host": "claude", "effort": "max"}}`,
			want:        PreferencesAdviser{Host: "claude"},
			wantWarning: `invalid preferences_adviser.effort "max"`,
		},
		{
			name:        "bad model takes the default",
			raw:         `{"preferences_adviser": {"host": "claude", "model": "opus; rm -rf"}}`,
			want:        PreferencesAdviser{Host: "claude"},
			wantWarning: `invalid preferences_adviser.model "opus; rm -rf"`,
		},
		{
			name:        "bad polish effort takes the default",
			raw:         `{"preferences_adviser": {"host": "codex", "polish": {"model": "gpt-6.1-sol", "effort": "xhigh"}}}`,
			want:        PreferencesAdviser{Host: "codex", Polish: AdviserModel{Model: "gpt-6.1-sol"}},
			wantWarning: `invalid preferences_adviser.polish.effort "xhigh"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, warned := loadCapturingStderr(t, tc.raw)
			if cfg.PreferencesAdviser != tc.want {
				t.Errorf("preferences_adviser = %+v, want %+v", cfg.PreferencesAdviser, tc.want)
			}
			if tc.wantWarning == "" && warned != "" || !strings.Contains(warned, tc.wantWarning) {
				t.Errorf("warning = %q, want %q", warned, tc.wantWarning)
			}
		})
	}
}

func TestPreferencesAdviserIsGlobalOnly(t *testing.T) {
	tests := []struct {
		name, global, want string
	}{
		{name: "project cannot override", global: `{"preferences_adviser": {"host": "claude", "model": "claude-haiku-5-5"}}`, want: "claude claude-haiku-5-5"},
		{name: "project cannot set", global: `{}`, want: " "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			homeDir, projectDir := t.TempDir(), t.TempDir()
			testutil.SetHome(t, homeDir)
			writeAuditConfig(t, filepath.Join(homeDir, ".hunkyard.config.json"), tc.global)
			writeAuditConfig(t, filepath.Join(projectDir, ".hunkyard.config.json"), `{"preferences_adviser": {"host": "codex", "model": "gpt-6.1-sol", "effort": "high"}}`)
			got := LoadConfig(projectDir).PreferencesAdviser
			if got.Host+" "+got.Model != tc.want || got.Effort != "" {
				t.Fatalf("preferences_adviser = %+v, want the global %q", got, tc.want)
			}
		})
	}
}

func TestPreferencesAdviserFor(t *testing.T) {
	tests := []struct {
		name    string
		setting PreferencesAdviser
		job     AdviserJob
		host    string
		want    AdviserModel
	}{
		{name: "resolve on claude", job: AdviserResolve, host: "claude", want: AdviserModel{"claude-sonnet-5-5", "medium"}},
		{name: "resolve on codex", job: AdviserResolve, host: "codex", want: AdviserModel{"gpt-6.2-sol", "medium"}},
		{name: "polish on claude", job: AdviserPolish, host: "claude", want: AdviserModel{"claude-opus-5-5", "high"}},
		{name: "polish on codex", job: AdviserPolish, host: "codex", want: AdviserModel{"gpt-6.2-sol", "high"}},
		{name: "resolve with its own model", setting: PreferencesAdviser{Model: "claude-haiku-5-5"}, job: AdviserResolve, host: "claude", want: AdviserModel{"claude-haiku-5-5", "medium"}},
		{name: "resolve with its own effort", setting: PreferencesAdviser{Effort: "low"}, job: AdviserResolve, host: "codex", want: AdviserModel{"gpt-6.2-sol", "low"}},
		{
			name: "polish ignores the resolve choice", setting: PreferencesAdviser{Model: "claude-haiku-5-5", Effort: "low"},
			job: AdviserPolish, host: "claude", want: AdviserModel{"claude-opus-5-5", "high"},
		},
		{
			name: "polish with its own effort", setting: PreferencesAdviser{Model: "claude-haiku-5-5", Polish: AdviserModel{Effort: "medium"}},
			job: AdviserPolish, host: "claude", want: AdviserModel{"claude-opus-5-5", "medium"},
		},
		{
			name: "polish with its own model", setting: PreferencesAdviser{Polish: AdviserModel{Model: "claude-fable-5-2"}},
			job: AdviserPolish, host: "claude", want: AdviserModel{"claude-fable-5-2", "high"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.setting.For(tc.job, tc.host); got != tc.want {
				t.Fatalf("For = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Every default is one the picker offers.
func TestAdviserDefaultsAreKnown(t *testing.T) {
	for _, job := range []AdviserJob{AdviserResolve, AdviserPolish} {
		for _, host := range AdviserHosts {
			defaults := AdviserDefault(job, host)
			if !slices.Contains(AdviserModels[host], defaults.Model) || !slices.Contains(AdviserEfforts, defaults.Effort) {
				t.Errorf("%s on %s: default %+v is not in the known lists", job, host, defaults)
			}
		}
	}
}

func TestValidAdviserModel(t *testing.T) {
	for model, want := range map[string]bool{
		"claude-sonnet-5-5": true, "gpt-6.2-sol": true, "org:model_v2.1": true, "M2": true,
		"": false, "two words": false, "a/b": false, "-x": false, ".hidden": false, "x;y": false, "é": false,
	} {
		if got := ValidAdviserModel(model); got != want {
			t.Errorf("ValidAdviserModel(%q) = %v, want %v", model, got, want)
		}
	}
}

func TestPreferencesAdviserSwitched(t *testing.T) {
	fable := AdviserModel{Model: "claude-fable-5-2", Effort: "medium"}
	resolveOnClaude := PreferencesAdviser{Host: "claude", Model: "claude-sonnet-5-5", Effort: "medium", Polish: fable}
	tests := []struct {
		name                string
		before              PreferencesAdviser
		use                 AdviserUse
		host, model, effort string
		want                PreferencesAdviser
	}{
		{
			name: "both jobs on an unset setting", use: AdviserForBoth, host: "claude", model: "claude-fable-5-2", effort: "high",
			want: PreferencesAdviser{Host: "claude", Model: "claude-fable-5-2", Effort: "high", Polish: AdviserModel{"claude-fable-5-2", "high"}},
		},
		{
			name: "both jobs replace the polish choice", before: resolveOnClaude, use: AdviserForBoth, host: "codex", model: "gpt-6.1-sol", effort: "low",
			want: PreferencesAdviser{Host: "codex", Model: "gpt-6.1-sol", Effort: "low", Polish: AdviserModel{"gpt-6.1-sol", "low"}},
		},
		{
			name: "auto resolve only keeps the polish choice", before: resolveOnClaude, use: AdviserForResolve, host: "claude", model: "claude-haiku-5-5", effort: "low",
			want: PreferencesAdviser{Host: "claude", Model: "claude-haiku-5-5", Effort: "low", Polish: fable},
		},
		{
			name: "auto resolve only on a new AI drops the old AI's polish model", before: resolveOnClaude, use: AdviserForResolve, host: "codex", model: "gpt-6.2-sol", effort: "medium",
			want: PreferencesAdviser{Host: "codex", Model: "gpt-6.2-sol", Effort: "medium", Polish: AdviserModel{Effort: "medium"}},
		},
		{
			name: "polish only keeps the rest", before: resolveOnClaude, use: AdviserForPolish, host: "claude", model: "claude-opus-5-5", effort: "high",
			want: PreferencesAdviser{Host: "claude", Model: "claude-sonnet-5-5", Effort: "medium", Polish: AdviserModel{"claude-opus-5-5", "high"}},
		},
		{
			name: "polish only leaves an unset host unset", use: AdviserForPolish, host: "codex", model: "gpt-6.1-sol", effort: "medium",
			want: PreferencesAdviser{Polish: AdviserModel{"gpt-6.1-sol", "medium"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.before.Switched(tc.use, tc.host, tc.model, tc.effort); got != tc.want {
				t.Fatalf("Switched = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSavePreferencesAdviser(t *testing.T) {
	tests := []struct {
		name                string
		existing            string // "" leaves the file missing
		use                 AdviserUse
		host, model, effort string
		want                PreferencesAdviser
		wantErr             string
	}{
		{name: "creates the file", use: AdviserForResolve, host: "claude", model: "claude-haiku-5-5", effort: "low", want: PreferencesAdviser{Host: "claude", Model: "claude-haiku-5-5", Effort: "low"}},
		{
			name: "both jobs", use: AdviserForBoth, existing: `{"port": 3456, "preferences_adviser": {"host": "claude", "polish": {"model": "claude-opus-5-5"}}}`,
			host: "claude", model: "claude-fable-5-2", effort: "high",
			want: PreferencesAdviser{Host: "claude", Model: "claude-fable-5-2", Effort: "high", Polish: AdviserModel{Model: "claude-fable-5-2", Effort: "high"}},
		},
		{
			name: "keeps other keys and the polish choice", use: AdviserForResolve, existing: `{"port": 3456, "preferences_maintenance": {"host": "codex"}, "preferences_adviser": {"host": "claude", "model": "x", "polish": {"model": "claude-fable-5-2", "effort": "medium"}}}`,
			host: "claude", model: "claude-opus-5-5", effort: "high",
			want: PreferencesAdviser{Host: "claude", Model: "claude-opus-5-5", Effort: "high", Polish: AdviserModel{Model: "claude-fable-5-2", Effort: "medium"}},
		},
		{
			name: "a new AI drops the polish model of the old one", use: AdviserForResolve, existing: `{"preferences_adviser": {"host": "claude", "polish": {"model": "claude-fable-5-2", "effort": "medium"}}}`,
			host: "codex", model: "gpt-6.2-sol", effort: "medium",
			want: PreferencesAdviser{Host: "codex", Model: "gpt-6.2-sol", Effort: "medium", Polish: AdviserModel{Effort: "medium"}},
		},
		{
			name: "polish only", use: AdviserForPolish, existing: `{"quiet": true, "preferences_adviser": {"host": "claude", "model": "claude-haiku-5-5"}}`,
			host: "claude", model: "claude-fable-5-2", effort: "low",
			want: PreferencesAdviser{Host: "claude", Model: "claude-haiku-5-5", Polish: AdviserModel{Model: "claude-fable-5-2", Effort: "low"}},
		},
		{
			name: "polish only cannot change the AI", use: AdviserForPolish, existing: `{"preferences_adviser": {"host": "claude"}}`,
			host: "codex", model: "gpt-6.2-sol", effort: "low", wantErr: "polish runs on claude, the AI auto resolve uses",
		},
		{name: "unknown use", use: "review", host: "claude", model: "claude-opus-5-5", effort: "low", wantErr: `unknown use "review"`},
		{name: "unknown host", use: AdviserForBoth, host: "gemini", model: "g", effort: "low", wantErr: `unknown AI "gemini"`},
		{name: "bad model", use: AdviserForBoth, host: "claude", model: "a b", effort: "low", wantErr: `invalid model id "a b"`},
		{name: "bad effort", use: AdviserForBoth, host: "claude", model: "claude-opus-5-5", effort: "max", wantErr: `invalid effort "max"`},
		{name: "unreadable file", use: AdviserForBoth, existing: `{not json`, host: "claude", model: "claude-opus-5-5", effort: "low", wantErr: "parsing "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			homeDir := t.TempDir()
			testutil.SetHome(t, homeDir)
			path := filepath.Join(homeDir, ".hunkyard.config.json")
			if tc.existing != "" {
				writeAuditConfig(t, path, tc.existing)
			}
			err := SavePreferencesAdviser(tc.use, tc.host, tc.model, tc.effort)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				if data, _ := os.ReadFile(path); string(data) != tc.existing {
					t.Fatalf("a refused save changed the file to %s", data)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			cfg, _, err := LoadConfigFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.PreferencesAdviser != tc.want {
				t.Fatalf("preferences_adviser = %+v, want %+v", cfg.PreferencesAdviser, tc.want)
			}
			var before, after map[string]any
			_ = json.Unmarshal([]byte(cmp.Or(tc.existing, "{}")), &before)
			data, _ := os.ReadFile(path)
			if err := json.Unmarshal(data, &after); err != nil {
				t.Fatal(err)
			}
			for key, value := range before {
				if key != "preferences_adviser" && !reflect.DeepEqual(after[key], value) {
					t.Errorf("%s = %v, want it kept as %v", key, after[key], value)
				}
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			// Windows has no POSIX permission bits.
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
				t.Errorf("file mode = %v, want 0600", info.Mode().Perm())
			}
		})
	}
}
