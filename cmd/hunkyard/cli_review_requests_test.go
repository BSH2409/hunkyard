//go:build !windows

package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	setup := toolsSetup{home}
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
		if state := toolRow(t, home, tools.ReviewRequests).Claude; state.State != toolstui.Off {
			t.Errorf("without %s: %+v", step.missing, state)
		}
		step.fix()
	}
	// There is no claude on PATH, and none is needed.
	if err := setup.Switch(tools.Claude, tools.ReviewRequests, true); err != nil {
		t.Fatal(err)
	}
	if state := toolRow(t, home, tools.ReviewRequests).Claude; state.State != toolstui.On || !reviewrequests.HasCron() {
		t.Errorf("%+v", state)
	}
	if err := reviewrequests.RemoveCron(home); err != nil {
		t.Fatal(err)
	}
	if state := toolRow(t, home, tools.ReviewRequests).Claude; state.State != toolstui.Off || !strings.Contains(state.Detail, "cron job is missing") {
		t.Errorf("%+v", state)
	}
	if err := setup.Switch(tools.Claude, tools.ReviewRequests, false); err != nil {
		t.Fatal(err)
	}
	// It belongs to no agent, so the Codex column has the same switch.
	if err := setup.Switch(tools.Codex, tools.ReviewRequests, true); err != nil {
		t.Error(err)
	}
	if state := toolRow(t, home, tools.ReviewRequests).Claude; state.State != toolstui.On {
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

func TestAPollStartsTheWorkerWhichSendsOneMessage(t *testing.T) {
	home := claudeHome(t)
	messages := make(chan string, 10)
	chat := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		messages <- string(body)
	}))
	t.Cleanup(chat.Close)
	setup := toolsSetup{home}
	folder := commandsOnly(t, map[string]string{"gh": signedInAsOctocat, "codex": "", "crontab": keptCrontab})
	for key, value := range map[string]string{tools.ReviewAccounts: "octocat", tools.ReviewRepositories: "example/*"} {
		if err := setup.SetOption(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := tools.SetWebhook(tools.File(home), chat.URL); err != nil {
		t.Fatal(err)
	}
	if err := setup.Switch(tools.Claude, tools.ReviewRequests, true); err != nil {
		t.Fatal(err)
	}
	// More lines than the limit, so that the answer needs neither Git nor an agent.
	pull := fmt.Sprintf(`{"id": "PR_7", "number": 7, "title": "Add a cart", "url": "https://github.com/example/shop/pull/7", "headRefOid": "b", "baseRefOid": "a", "state": "OPEN", "additions": 100001,
"author": {"login": "hubot"}, "repository": {"nameWithOwner": "example/shop"},
"timelineItems": {"nodes": [{"id": "E1", "createdAt": %q, "actor": {"login": "hubot"}, "requestedReviewer": {"login": "octocat"}}]}}`, time.Now().Add(time.Second).UTC().Format(time.RFC3339))
	script := `#!/bin/sh
case "$*" in
"auth token"*) echo token ;;
*user-review-requested:octocat*) echo '{"data": {"search": {"nodes": [` + pull + `]}}}' ;;
*mentions:octocat*) echo '{"data": {"search": {"nodes": []}}}' ;;
*graphql*) echo '{"data": {"repository": {"pullRequest": ` + pull + `}}}' ;;
*/permission*) echo '{"permission": "write"}' ;;
*/compare/*) echo '{"merge_base_commit": {"sha": "a"}}' ;;
*) echo "[]" ;;
esac`
	if err := os.WriteFile(filepath.Join(folder, "gh"), []byte(script), 0o755); err != nil { //nolint:gosec // A command has to be executable.
		t.Fatal(err)
	}

	if err := pollReviewRequests(home); err != nil {
		t.Fatal(err)
	}
	select {
	case message := <-messages:
		if !strings.Contains(message, "Add a cart") || !strings.Contains(message, "100001 lines") {
			t.Errorf("message %s", message)
		}
	case <-time.After(20 * time.Second):
		log, _ := os.ReadFile(reviewrequests.LogFile(home))
		t.Fatalf("no message; the worker's log:\n%s", log)
	}
	// A poll that finds the same request again has nothing to do.
	if err := pollReviewRequests(home); err != nil {
		t.Fatal(err)
	}
	select {
	case message := <-messages:
		t.Errorf("a second message %s", message)
	case <-time.After(time.Second):
	}
}

func TestAnotherAgentStartsWithItsOwnModels(t *testing.T) {
	home := claudeHome(t)
	commandsOnly(t, nil)
	setup := toolsSetup{home}
	for _, step := range []struct{ key, value, model, helper string }{
		{tools.ReviewModel, "gpt-new", "gpt-new", ""},
		{tools.ReviewHelperModel, "gpt-small", "gpt-new", "gpt-small"},
		{tools.ReviewAgent, "codex", "gpt-new", "gpt-small"},
		{tools.ReviewAgent, "claude", "", ""},
		{tools.ReviewHelperModel, "claude-sonnet-5-6", "", ""},
		{tools.ReviewHelperModel, "claude-opus-5-5", "", "claude-opus-5-5"},
		{tools.ReviewModel, "claude-sonnet-5-5", "claude-sonnet-5-5", "claude-opus-5-5"},
		{tools.ReviewHelperModel, "claude-sonnet-5-5", "claude-sonnet-5-5", ""},
		{tools.ReviewModel, "claude-opus-5-5", "", ""},
	} {
		if err := setup.SetOption(step.key, step.value); err != nil {
			t.Fatal(err)
		}
		switches, err := tools.Read(tools.File(home))
		if model, helper := switches.Option(tools.ReviewModel), switches.Option(tools.ReviewHelperModel); err != nil || model != step.model || helper != step.helper {
			t.Errorf("after %s %s: model %q, helper %q, %v", step.key, step.value, model, helper, err)
		}
	}
}
