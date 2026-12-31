package selfupdate

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestCanShowNotice(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	none := env(nil)
	tests := []struct {
		name      string
		command   string
		args      []string
		getenv    func(string) string
		terminal  bool
		source    string
		configOff bool
		want      bool
	}{
		{"status on a terminal", "status", nil, none, true, buildinfo.SourceRelease, false, true},
		{"bare review on a terminal", "review", nil, none, true, buildinfo.SourceRelease, false, true},
		{"preferences yard", "preferences yard", nil, none, true, buildinfo.SourceRelease, false, true},
		{"not a terminal", "status", nil, none, false, buildinfo.SourceRelease, false, false},
		{"CI", "status", nil, env(map[string]string{"CI": "true"}), true, buildinfo.SourceRelease, false, false},
		{"--json", "status", []string{"--json"}, none, true, buildinfo.SourceRelease, false, false},
		{"go install", "status", nil, none, true, buildinfo.SourceGoInstall, false, false},
		{"env opt-out", "status", nil, env(map[string]string{"HUNKYARD_NO_UPDATE_CHECK": "1"}), true, buildinfo.SourceRelease, false, false},
		{"config opt-out", "status", nil, none, true, buildinfo.SourceRelease, true, false},
		{"feedback", "feedback", nil, none, true, buildinfo.SourceRelease, false, false},
		{"preferences hook", "preferences", []string{"hook"}, none, true, buildinfo.SourceRelease, false, false},
		{"comment", "comment", nil, none, true, buildinfo.SourceRelease, false, false},
		{"_serve", "_serve", nil, none, true, buildinfo.SourceRelease, false, false},
	}
	for _, tt := range tests {
		if got := canShowNotice(tt.command, tt.args, tt.getenv, tt.terminal, tt.source, tt.configOff); got != tt.want {
			t.Errorf("%s: canShowNotice = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestNoticeText(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	setRunningVersion(t, "v2.0.0")
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if err := saveUpdateCheck(UpdateCheck{CheckedAt: now.Add(-time.Hour), Latest: "v2.1.0"}); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cached, _ := ReadUpdateCheck()
	printNotice(cached, &stderr)
	if claimDueCheck(now, cached) {
		t.Fatal("refresh due after an hour")
	}
	want := "Hunkyard v2.1.0 is available (you have v2.0.0). Run \"hunkyard update\".\n"
	if stderr.String() != want {
		t.Fatalf("notice = %q, want %q", stderr.String(), want)
	}
}

func TestNoticeSilentWhenCurrent(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	setRunningVersion(t, "v2.1.0")
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if err := saveUpdateCheck(UpdateCheck{CheckedAt: now, Latest: "v2.1.0"}); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cached, _ := ReadUpdateCheck()
	printNotice(cached, &stderr)
	if stderr.Len() != 0 {
		t.Fatalf("notice = %q", stderr.String())
	}
}

func TestCacheExpiry(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	setRunningVersion(t, "v2.1.0")
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	claimAt := func(now time.Time) bool {
		cached, _ := ReadUpdateCheck()
		return claimDueCheck(now, cached)
	}
	if !claimAt(now) {
		t.Fatal("no cache: refresh not due")
	}
	if cached, ok := ReadUpdateCheck(); !ok || !cached.CheckedAt.Equal(now) {
		t.Fatalf("checked_at not bumped before the refresh: %+v, %v", cached, ok)
	}
	if claimAt(now.Add(23 * time.Hour)) {
		t.Fatal("refresh due after 23 hours")
	}
	if !claimAt(now.Add(25 * time.Hour)) {
		t.Fatal("refresh not due after 25 hours")
	}
	if cached, _ := ReadUpdateCheck(); !cached.CheckedAt.Equal(now.Add(25 * time.Hour)) {
		t.Fatalf("checked_at = %v", cached.CheckedAt)
	}
}

func TestUpdateSavesCheck(t *testing.T) {
	setRunningVersion(t, "v2.1.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
	env := testEnvironment(t, binary)
	if got := runTestUpdate(t, r, UpdateOptions{CheckOnly: true}, env, ""); got.code != 0 {
		t.Fatalf("%+v", got)
	}
	if cached, ok := ReadUpdateCheck(); !ok || cached.Latest != "v2.1.0" {
		t.Fatalf("cache = %+v, %v", cached, ok)
	}
}

func TestUpdatesInstallThemselvesUnlessTurnedOff(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		env          map[string]string
		want         bool
	}{
		{"by default", "", nil, true},
		{"turned off", `{"auto_update":false}`, nil, false},
		{"turned off by the environment", "", map[string]string{"HUNKYARD_AUTO_UPDATE": "0"}, false},
		{"turned on by the environment", `{"auto_update":false}`, map[string]string{"HUNKYARD_AUTO_UPDATE": "1"}, true},
		{"without update checks", `{"no_update_check":true}`, nil, false},
		{"in CI", "", map[string]string{"CI": "true"}, false},
		{"config that cannot be read", `{"auto_update":false`, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			testutil.SetHome(t, home)
			for _, name := range []string{"CI", "HUNKYARD_AUTO_UPDATE", "HUNKYARD_NO_UPDATE_CHECK"} {
				t.Setenv(name, tc.env[name])
			}
			if tc.config != "" {
				if err := os.WriteFile(config.GlobalConfigPath(), []byte(tc.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := installsAutomatically(); got != tc.want {
				t.Errorf("installsAutomatically() = %v, want %v", got, tc.want)
			}
		})
	}
}
