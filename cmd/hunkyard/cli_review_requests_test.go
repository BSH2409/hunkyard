//go:build !windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/reviewrequests"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/toolstui"
)

// commandsOnly leaves nothing on PATH but the given shell scripts.
func commandsOnly(t *testing.T, scripts map[string]string) string {
	t.Helper()
	folder := t.TempDir()
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil { //nolint:gosec // A command has to be executable.
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", folder)
	return folder
}

const (
	signedInAsOctocat = `case "$*" in *"--user octocat") echo token;; *) echo "no oauth token found" >&2; exit 1;; esac`
	keptCrontab       = `table="${0%/*}/table"
if [ "$1" = "-l" ]; then [ -f "$table" ] || { echo "no crontab for octocat" >&2; exit 1; }; while IFS= read -r line; do printf '%s\n' "$line"; done < "$table"
else : > "$table"; while IFS= read -r line; do printf '%s\n' "$line" >> "$table"; done; fi`
)

func TestSwitchingOnNamesWhatIsMissing(t *testing.T) {
	home := claudeHome(t)
	folder := commandsOnly(t, nil)
	setup := hostTools{home}
	add := func(name, script string) func() {
		return func() {
			if err := os.WriteFile(filepath.Join(folder, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil { //nolint:gosec // A command has to be executable.
				t.Fatal(err)
			}
		}
	}
	set := func(key, value string) func() {
		return func() {
			if err := setup.SetOption(key, value); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, step := range []struct {
		missing string
		fix     func()
	}{
		{"hunkyard tools notify URL", func() {
			if err := tools.SetWebhook(tools.File(home), "https://chat.example/key"); err != nil {
				t.Fatal(err)
			}
		}},
		{"review-requests.accounts", set(tools.ReviewAccounts, "octocat, octocat-work")},
		{"review-requests.repositories", set(tools.ReviewRepositories, "example/*")},
		{"gh is not on PATH", add("gh", signedInAsOctocat)},
		{"codex is not on PATH", add("codex", "")},
		{"crontab is not on PATH", add("crontab", keptCrontab)},
		{"gh is not signed in as octocat-work", set(tools.ReviewAccounts, "octocat")},
	} {
		if err := setup.Switch(tools.Claude, tools.ReviewRequests, true); err == nil || !strings.Contains(err.Error(), step.missing) {
			t.Errorf("without %s: %v", step.missing, err)
		}
		if state := toolStates(t, home)[tools.ReviewRequests]; state.State != toolstui.Off {
			t.Errorf("without %s: %+v", step.missing, state)
		}
		step.fix()
	}
	// There is no claude on PATH, and none is needed.
	if err := setup.Switch(tools.Claude, tools.ReviewRequests, true); err != nil {
		t.Fatal(err)
	}
	if state := toolStates(t, home)[tools.ReviewRequests]; state.State != toolstui.On || !reviewrequests.HasCron() {
		t.Errorf("%+v", state)
	}
	if err := reviewrequests.RemoveCron(home); err != nil {
		t.Fatal(err)
	}
	if state := toolStates(t, home)[tools.ReviewRequests]; state.State != toolstui.Off || !strings.Contains(state.Detail, "cron job is missing") {
		t.Errorf("%+v", state)
	}
	if err := setup.Switch(tools.Claude, tools.ReviewRequests, false); err != nil {
		t.Fatal(err)
	}
	// It belongs to no agent, so the Codex column has the same switch.
	if err := setup.Switch(tools.Codex, tools.ReviewRequests, true); err != nil {
		t.Error(err)
	}
	if state := toolStates(t, home)[tools.ReviewRequests]; state.State != toolstui.On {
		t.Errorf("%+v", state)
	}
}

func TestReviewsAreListed(t *testing.T) {
	home := claudeHome(t)
	var out bytes.Buffer
	if err := toolsReviews(&out, home, nil); err != nil || !strings.Contains(out.String(), "No review requests yet.") {
		t.Errorf("%s, %v", out.String(), err)
	}
	out.Reset()
	if err := toolsReviews(&out, home, []string{"--json"}); err != nil || !strings.Contains(out.String(), `"reviews": []`) {
		t.Errorf("%s, %v", out.String(), err)
	}
	if err := toolsReviews(&out, home, []string{"--other"}); err == nil {
		t.Error("an unknown flag passed")
	}
	if err := toolsReviews(&out, home, []string{"--clear"}); err != nil {
		t.Error(err)
	}
}
