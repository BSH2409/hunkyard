package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

// hookServer is an owned review, as every daemon runs one, with its own home.
func hookServer(t *testing.T) (*Server, *Session, string) {
	t.Helper()
	s, sess, _, home := ownedHookServer(t)
	return s, sess, home
}

func ownedHookServer(t *testing.T) (*Server, *Session, *feedback.Owner, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell hooks are tested on unix")
	}
	home := t.TempDir()
	testutil.SetHome(t, home)
	s, sess, owner, _ := approvalServer(t)
	s.DisableRemoteFeatures()
	s.homeDir = home
	s.projectDir = sess.RepoRoot
	return s, sess, owner, home
}

func writeHooks(t *testing.T, dir string, hooks map[string]string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"hooks": hooks})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hunkyard.config.json"), body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func trustProject(t *testing.T, s *Server, mode string) {
	t.Helper()
	if code := answerTrust(t, s, mode, projectTrust(t, s).ContentHash); code != http.StatusOK {
		t.Fatalf("trust: %d", code)
	}
}

type trustConfig struct {
	Untrusted   bool   `json:"project_prompts_untrusted"`
	Preview     string `json:"project_prompt_preview"`
	ContentHash string `json:"project_prompt_content_hash"`
}

func projectTrust(t *testing.T, s *Server) (cfg trustConfig) {
	t.Helper()
	if err := json.Unmarshal(serve(s, http.MethodGet, "/api/config", "", nil).Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func answerTrust(t *testing.T, s *Server, mode, contentHash string) int {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"mode": mode, "content_hash": contentHash})
	return serve(s, http.MethodPost, "/api/project-prompts/trust", string(body), nil).Code
}

func TestTrustCoversOnlyTheCommandsThatWereShown(t *testing.T) {
	for _, mode := range []string{"until_change", "always"} {
		t.Run(mode, func(t *testing.T) {
			s, sess, _ := hookServer(t)
			writeHooks(t, sess.RepoRoot, map[string]string{"on_finish_approved": "inline:./shown"})
			shown := projectTrust(t, s)
			writeHooks(t, sess.RepoRoot, map[string]string{"on_finish_approved": "inline:./changed-since"})
			if code := answerTrust(t, s, mode, shown.ContentHash); code != http.StatusConflict {
				t.Fatalf("trust for commands that changed: %d, want 409", code)
			}
			if !projectTrust(t, s).Untrusted {
				t.Fatal("the project is trusted")
			}
		})
	}
}

func hookOutput(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func TestPublishRunsTheHookForItsDisposition(t *testing.T) {
	tests := []struct {
		name        string
		disposition string
		openComment bool
		want        string
	}{
		{"approve", "approve", false, "approved true 0"},
		{"approve with an open comment", "approve", true, "approved true 1"},
		{"request changes", "request_changes", true, "unresolved false 1"},
		{"comment", "comment", true, "unresolved false 1"},
		{"comment with nothing open", "comment", false, "unresolved false 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, sess, home := hookServer(t)
			if tt.openComment {
				addUnresolvedComment(t, sess)
			}
			out := filepath.Join(home, "out")
			writeHooks(t, home, map[string]string{
				"on_finish_approved":   `inline:printf "approved $HUNKYARD_APPROVED $HUNKYARD_UNRESOLVED_COUNT" >> '` + out + `'`,
				"on_finish_unresolved": `inline:printf "unresolved $HUNKYARD_APPROVED $HUNKYARD_UNRESOLVED_COUNT" >> '` + out + `'`,
			})
			publishAs(t, s, "r1", tt.disposition)
			if got := hookOutput(t, out); got != tt.want {
				t.Fatalf("hook wrote %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPublishRunsTheHookOncePerPublication(t *testing.T) {
	s, _, home := hookServer(t)
	out := filepath.Join(home, "out")
	writeHooks(t, home, map[string]string{"on_finish_approved": `inline:printf x >> '` + out + `'`})
	publishAs(t, s, "r1", "approve")
	publishAs(t, s, "r1", "approve")
	if got := hookOutput(t, out); got != "x" {
		t.Fatalf("a retried submit ran the hook %d times, want 1", len(got))
	}
	publishAs(t, s, "r2", "approve")
	if got := hookOutput(t, out); got != "xx" {
		t.Fatalf("a second publication left %d runs, want 2", len(got))
	}
	publishAs(t, s, "r1", "approve")
	if got := hookOutput(t, out); got != "xx" {
		t.Fatalf("a retry after another publication left %d runs, want 2", len(got))
	}
}

func TestPublishAnswersThePageBeforeTheHookAndTheAgentAfterIt(t *testing.T) {
	s, _, owner, home := ownedHookServer(t)
	release := filepath.Join(home, "release")
	started := filepath.Join(home, "started")
	writeHooks(t, home, map[string]string{
		"on_finish_approved": `inline:touch '` + started + `'; while [ ! -e '` + release + `' ]; do sleep 0.01; done`,
	})
	web := httptest.NewServer(s)
	defer web.Close()
	defer func() { _ = os.WriteFile(release, nil, 0o600) }()

	resp, err := http.Post(web.URL+"/api/finish", "application/json", strings.NewReader(`{"request_id":"r1","disposition":"approve"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var answer struct{ Status string }
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil || answer.Status != "published" {
		t.Fatalf("answer while the hook runs = %+v, %v", answer, err)
	}
	waitFor(t, func() bool { _, err := os.Stat(started); return err == nil })
	if status := awaitFeedback(t, s, owner, "50ms"); status != "pending" {
		t.Fatalf("the agent was told %q while the hook runs", status)
	}
	told := make(chan string, 1)
	go func() { told <- awaitFeedback(t, s, owner, "5s") }()
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if status := <-told; status != "published" {
		t.Fatalf("the agent was told %q after the hook", status)
	}
}

func awaitFeedback(t *testing.T, s *Server, owner *feedback.Owner, timeout string) string {
	t.Helper()
	rec := serve(s, http.MethodGet, "/api/feedback/await?timeout="+timeout, "", map[string]string{feedback.OwnerHeader: owner.Credential()})
	var answer struct{ Status string }
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Errorf("await: %d %s", rec.Code, rec.Body)
	}
	return answer.Status
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if done() {
			return
		}
	}
	t.Fatal("timed out")
}

func TestPublishSucceedsWhenTheHookFails(t *testing.T) {
	s, _, home := hookServer(t)
	writeHooks(t, home, map[string]string{"on_finish_approved": "inline:exit 7"})
	publishAs(t, s, "r1", "approve")
}

func TestPublishGatesProjectHooksOnTrust(t *testing.T) {
	for _, mode := range []string{"", "always", "until_change", "defaults"} {
		t.Run("trust "+mode, func(t *testing.T) {
			s, sess, home := hookServer(t)
			out := filepath.Join(home, "out")
			writeHooks(t, sess.RepoRoot, map[string]string{"on_finish_approved": `inline:printf x > '` + out + `'`})
			if mode == "" {
				if rec := serve(s, http.MethodPost, "/api/finish", `{"request_id":"r1","disposition":"approve"}`, nil); rec.Code != http.StatusForbidden {
					t.Fatalf("an untrusted project published: %d", rec.Code)
				}
			} else {
				trustProject(t, s, mode)
				publishAs(t, s, "r1", "approve")
			}
			want := ""
			if mode == "always" || mode == "until_change" {
				want = "x"
			}
			if got := hookOutput(t, out); got != want {
				t.Fatalf("hook wrote %q, want %q", got, want)
			}
		})
	}
}

func TestPublishRunsADiscoveredHookScript(t *testing.T) {
	s, sess, home := hookServer(t)
	out := filepath.Join(home, "out")
	dir := filepath.Join(sess.RepoRoot, ".hunkyard", "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "on_finish_approved.sh"), []byte("#!/bin/sh\nprintf %s \"$HUNKYARD_MODE\" > '"+out+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	trustProject(t, s, "always")
	publishAs(t, s, "r1", "approve")
	if got := hookOutput(t, out); got != "files" {
		t.Fatalf("hook wrote %q, want the review mode", got)
	}
}

// addUnresolvedComment adds an open comment to the first file.
func addUnresolvedComment(t *testing.T, sess *Session) {
	t.Helper()
	sess.Files[0].Comments = append(sess.Files[0].Comments, Comment{ID: "c_test1", Author: "Tester", Body: "please fix"})
	if err := sess.SyncWriteFiles(); err != nil {
		t.Fatal(err)
	}
}

func TestConfigPreviewsProjectHookCommands(t *testing.T) {
	s, sess, home := hookServer(t)
	writeHooks(t, sess.RepoRoot, map[string]string{"on_finish_approved": "inline:./deploy --now"})
	dir := filepath.Join(sess.RepoRoot, ".hunkyard", "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "on_finish_unresolved.sh"), []byte("#!/bin/sh\necho from-script\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	preview := projectTrust(t, s).Preview
	for _, want := range []string{"./deploy --now", "echo from-script"} {
		if !strings.Contains(preview, want) {
			t.Errorf("preview %q lacks %q", preview, want)
		}
	}
	// The user's own config wins over a script found in the project.
	writeHooks(t, home, map[string]string{"on_finish_unresolved": "inline:./mine"})
	if preview := projectTrust(t, s).Preview; strings.Contains(preview, "from-script") || strings.Contains(preview, "./mine") {
		t.Errorf("preview %q shows a command the project does not run", preview)
	}
}

// TestHandleConfig_ProjectHookSources lists hook config and discovered scripts
// in the trust payload shown before the user trusts a project.
func TestHandleConfig_ProjectHookSources(t *testing.T) {
	s, session := newTestServer(t)
	dir := session.RepoRoot
	hooksDir := filepath.Join(dir, ".hunkyard", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooksDir, "on_finish_approved.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hunkyard.config.json"), []byte(`{"hooks":{"on_finish_unresolved":"file:.hunkyard/hooks/notify.sh"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/api/config", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["project_prompts_untrusted"] != true {
		t.Fatalf("untrusted = %v", resp["project_prompts_untrusted"])
	}
	raw, ok := resp["project_prompt_sources"].([]any)
	if !ok {
		t.Fatalf("sources = %T %v", resp["project_prompt_sources"], resp["project_prompt_sources"])
	}
	sources := make([]string, len(raw))
	for i, v := range raw {
		sources[i], _ = v.(string)
	}
	hasConfig := false
	hasFile := false
	hasDiscovered := false
	for _, src := range sources {
		switch src {
		case "project:.hunkyard.config.json":
			hasConfig = true
		case "project:.hunkyard/hooks/notify.sh":
			hasFile = true
		case "project:.hunkyard/hooks/on_finish_approved.sh":
			hasDiscovered = true
		}
	}
	if !hasConfig || !hasFile || !hasDiscovered {
		t.Fatalf("sources = %v, want config + file + discovered hook paths", sources)
	}
}
