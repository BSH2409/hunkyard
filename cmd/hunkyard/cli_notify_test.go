//go:build !windows

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

// chatServer collects what was posted, and refuses while its status is an error.
type chatServer struct {
	address string
	status  int
	posts   []string
}

func startChatServer(t *testing.T) *chatServer {
	t.Helper()
	chat := &chatServer{status: http.StatusOK}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		chat.posts = append(chat.posts, string(body))
		w.WriteHeader(chat.status)
	}))
	t.Cleanup(server.Close)
	chat.address = server.URL + "/hook?token=fixture"
	return chat
}

func TestSettingAWebhookSendsATestMessageFirst(t *testing.T) {
	home, chat := claudeHome(t), startChatServer(t)
	writeClaudeProfile(t, home, ".claude", nil, true)
	chat.status = http.StatusNotFound
	if err := toolsNotify(io.Discard, home, []string{chat.address}); err == nil {
		t.Fatal("a refused webhook was saved")
	}
	if switches, _ := tools.Read(tools.File(home)); switches.Webhook != "" || switches.IsOn(tools.Claude, tools.Notify) {
		t.Fatalf("switches = %+v", switches)
	}
	chat.status = http.StatusOK
	var out bytes.Buffer
	if err := toolsNotify(&out, home, []string{chat.address}); err != nil {
		t.Fatal(err)
	}
	switches, err := tools.Read(tools.File(home))
	if err != nil || switches.Webhook != chat.address || !switches.IsOn(tools.Claude, tools.Notify) {
		t.Fatalf("switches = %+v, %v", switches, err)
	}
	if err := toolsNotify(&out, home, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "fixture") || !strings.Contains(out.String(), "127.0.0.1") {
		t.Errorf("printed %s", out.String())
	}
	if err := toolsNotify(&out, home, []string{"--clear"}); err != nil {
		t.Fatal(err)
	}
	if switches, _ := tools.Read(tools.File(home)); switches.Webhook != "" {
		t.Error("--clear kept the webhook")
	}
}

func TestNotifySaysWhereAMessageComesFrom(t *testing.T) {
	home, chat := t.TempDir(), startChatServer(t)
	repo := testutil.InitTestRepo(t)
	testutil.Git(t, repo, "checkout", "-q", "-B", "dev/export")
	message := webhook.Message{Kind: webhook.Waiting, Title: "Which database?"}
	if err := sendNotification(home, repo, message); err == nil || !strings.Contains(err.Error(), "hunkyard tools notify") {
		t.Errorf("without a webhook: %v", err)
	}
	if err := tools.SetWebhook(tools.File(home), chat.address); err != nil {
		t.Fatal(err)
	}
	if err := sendNotification(home, repo, message); err == nil || !strings.Contains(err.Error(), "is off") {
		t.Errorf("switched off: %v", err)
	}
	if err := tools.Switch(tools.File(home), tools.Claude, tools.Notify, true); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "session-1")
	if sent := fromSession(repo, message); sent.Thread != "claude:session-1" {
		t.Errorf("thread = %q", sent.Thread)
	}
	if err := sendNotification(home, repo, message); err != nil {
		t.Fatal(err)
	}
	if len(chat.posts) != 1 || !strings.Contains(chat.posts[0], " · dev/export") {
		t.Errorf("posts = %q", chat.posts)
	}
}

func TestSwitchingNotifyOnSaysHowToSetAWebhook(t *testing.T) {
	home := claudeHome(t)
	writeClaudeProfile(t, home, ".claude", nil, true)
	if err := switchClaudeTool(home, tools.Notify, true); err != nil {
		t.Fatal(err)
	}
	report := func(asJSON bool) string {
		var out bytes.Buffer
		if !reportTools(&out, os.Stderr, hostTools{home}, nil, asJSON) {
			t.Fatal("no report")
		}
		return out.String()
	}
	if !strings.Contains(report(false), "hunkyard tools notify URL") {
		t.Errorf("no hint in\n%s", report(false))
	}
	if err := tools.SetWebhook(tools.File(home), "https://example.com/fixture"); err != nil {
		t.Fatal(err)
	}
	if text := report(false) + report(true); strings.Contains(text, "tools notify") || strings.Contains(text, "fixture") {
		t.Errorf("report with a webhook:\n%s", text)
	}
}
