package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadAutoPolish(t *testing.T) {
	on, off := true, false
	tests := []struct {
		name        string
		raw         string
		wantAuto    *bool
		wantEnabled bool
		wantRaw     string
		wantEvery   time.Duration
		wantWarning string
	}{
		{name: "unset", raw: `{}`, wantEnabled: true, wantEvery: 24 * time.Hour},
		{name: "maintenance without polish", raw: `{"preferences_maintenance": {"host": "claude"}}`, wantEnabled: true, wantEvery: 24 * time.Hour},
		{name: "on", raw: `{"preferences_maintenance": {"polish": {"auto": true}}}`, wantAuto: &on, wantEnabled: true, wantEvery: 24 * time.Hour},
		{name: "off", raw: `{"preferences_maintenance": {"polish": {"auto": false}}}`, wantAuto: &off, wantEvery: 24 * time.Hour},
		{name: "hours", raw: `{"preferences_maintenance": {"polish": {"interval": "12h"}}}`, wantEnabled: true, wantRaw: "12h", wantEvery: 12 * time.Hour},
		{name: "the shortest interval", raw: `{"preferences_maintenance": {"polish": {"interval": "1h"}}}`, wantEnabled: true, wantRaw: "1h", wantEvery: time.Hour},
		{name: "one day", raw: `{"preferences_maintenance": {"polish": {"interval": "1d"}}}`, wantEnabled: true, wantRaw: "1d", wantEvery: 24 * time.Hour},
		{name: "a week, off", raw: `{"preferences_maintenance": {"polish": {"auto": false, "interval": "7d"}}}`, wantAuto: &off, wantRaw: "7d", wantEvery: 7 * 24 * time.Hour},
		{name: "minutes are not a unit", raw: `{"preferences_maintenance": {"polish": {"interval": "90m"}}}`, wantEnabled: true, wantEvery: 24 * time.Hour, wantWarning: `invalid preferences_maintenance.polish.interval "90m"`},
		{name: "zero", raw: `{"preferences_maintenance": {"polish": {"interval": "0h"}}}`, wantEnabled: true, wantEvery: 24 * time.Hour, wantWarning: `invalid preferences_maintenance.polish.interval "0h"`},
		{name: "negative", raw: `{"preferences_maintenance": {"polish": {"interval": "-1d"}}}`, wantEnabled: true, wantEvery: 24 * time.Hour, wantWarning: `invalid preferences_maintenance.polish.interval "-1d"`},
		{name: "a fraction", raw: `{"preferences_maintenance": {"polish": {"interval": "1.5d"}}}`, wantEnabled: true, wantEvery: 24 * time.Hour, wantWarning: `invalid preferences_maintenance.polish.interval "1.5d"`},
		{name: "no unit", raw: `{"preferences_maintenance": {"polish": {"interval": "24"}}}`, wantEnabled: true, wantEvery: 24 * time.Hour, wantWarning: `invalid preferences_maintenance.polish.interval "24"`},
		{name: "words", raw: `{"preferences_maintenance": {"polish": {"interval": "daily"}}}`, wantEnabled: true, wantEvery: 24 * time.Hour, wantWarning: `invalid preferences_maintenance.polish.interval "daily"`},
		{name: "past a year", raw: `{"preferences_maintenance": {"polish": {"interval": "366d"}}}`, wantEnabled: true, wantEvery: 24 * time.Hour, wantWarning: `invalid preferences_maintenance.polish.interval "366d"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, warned := loadCapturingStderr(t, tc.raw)
			polish := cfg.PreferencesMaintenance.Polish
			if (polish.Auto == nil) != (tc.wantAuto == nil) || polish.Auto != nil && *polish.Auto != *tc.wantAuto {
				t.Errorf("auto = %v, want %v", polish.Auto, tc.wantAuto)
			}
			if polish.Enabled() != tc.wantEnabled || polish.Interval != tc.wantRaw || polish.Every() != tc.wantEvery {
				t.Errorf("enabled %v interval %q every %v; want %v %q %v", polish.Enabled(), polish.Interval, polish.Every(), tc.wantEnabled, tc.wantRaw, tc.wantEvery)
			}
			if tc.wantWarning == "" && warned != "" || tc.wantWarning != "" && !strings.Contains(warned, tc.wantWarning) {
				t.Errorf("warning = %q, want %q", warned, tc.wantWarning)
			}
			if tc.wantWarning != "" && !strings.Contains(warned, "using 1d") {
				t.Errorf("warning %q does not say the default applies", warned)
			}
		})
	}
}

func TestAutoPolishRoundTrips(t *testing.T) {
	off := false
	tests := []struct {
		name    string
		in      PreferencesMaintenance
		written string
	}{
		{name: "unset is left out", in: PreferencesMaintenance{Host: "claude"}, written: `{"host":"claude"}`},
		{name: "off with an interval", in: PreferencesMaintenance{Host: "codex", Polish: AutoPolish{Auto: &off, Interval: "12h"}}, written: `{"host":"codex","polish":{"auto":false,"interval":"12h"}}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.in)
			if err != nil || string(data) != tc.written {
				t.Fatalf("marshal = %s %v, want %s", data, err, tc.written)
			}
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(`{"preferences_maintenance":`+string(data)+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, _, err := LoadConfigFile(path)
			if err != nil {
				t.Fatal(err)
			}
			again, _ := json.Marshal(cfg.PreferencesMaintenance)
			if string(again) != tc.written {
				t.Fatalf("read back %s, want %s", again, tc.written)
			}
		})
	}
}

func TestAutoPolishIsGlobalOnly(t *testing.T) {
	off := false
	global := Config{PreferencesMaintenance: PreferencesMaintenance{Host: "claude"}}
	project := Config{PreferencesMaintenance: PreferencesMaintenance{Host: "claude", Polish: AutoPolish{Auto: &off, Interval: "1h"}}}
	merged := mergeConfigs(global, project, ConfigPresence{})
	if polish := merged.PreferencesMaintenance.Polish; polish.Auto != nil || polish.Interval != "" {
		t.Fatalf("project config changed auto polish: %+v", polish)
	}
}

func TestResolvedKeepsAutoPolish(t *testing.T) {
	off := false
	in := PreferencesMaintenance{Host: "claude", Polish: AutoPolish{Auto: &off, Interval: "2d"}}
	if got := in.Resolved().Polish; got.Auto != &off || got.Interval != "2d" {
		t.Fatalf("Resolved dropped polish: %+v", got)
	}
}
