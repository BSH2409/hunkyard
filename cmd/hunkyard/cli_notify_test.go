//go:build !windows

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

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

func TestNotifyDoesNotWaitForTheChat(t *testing.T) {
	home, repo := t.TempDir(), testutil.InitTestRepo(t)
	testutil.Git(t, repo, "checkout", "-q", "-B", "dev/export")
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "session-1")
	posted, answer := make(chan string, 1), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		posted <- string(body)
		<-answer
	}))
	defer server.Close()
	defer close(answer)
	message := webhook.Message{Kind: webhook.Waiting, Title: "Which database?"}
	if err := startNotification(home, repo, message); err == nil || !strings.Contains(err.Error(), "hunkyard tools notify") {
		t.Errorf("without a webhook: %v", err)
	}
	if err := tools.SetWebhook(tools.File(home), server.URL); err != nil {
		t.Fatal(err)
	}
	if err := startNotification(home, repo, message); err == nil || !strings.Contains(err.Error(), "is off") {
		t.Errorf("switched off: %v", err)
	}
	if err := tools.Switch(tools.File(home), tools.Claude, tools.Notify, true); err != nil {
		t.Fatal(err)
	}
	if sent := fromSession(repo, message); sent.Thread != "claude:session-1" {
		t.Errorf("thread = %q", sent.Thread)
	}
	// The chat answers only after this returns.
	if err := startNotification(home, repo, message); err != nil {
		t.Fatal(err)
	}
	select {
	case body := <-posted:
		if !strings.Contains(body, "Which database?") || !strings.Contains(body, " · dev/export") {
			t.Errorf("posted %s", body)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("nothing was posted")
	}
}

func TestNotifyIsForAUserWhoIsAway(t *testing.T) {
	now := time.Now()
	for activeAt, want := range map[string]time.Duration{
		"": 0, "soon": 0,
		strconv.FormatInt(now.Add(-40*time.Second).UnixMilli(), 10): 40 * time.Second,
		strconv.FormatInt(now.Add(-4*time.Minute).UnixMilli(), 10):  0,
	} {
		t.Setenv("HUNKYARD_USER_ACTIVE_AT", activeAt)
		ago, isHere := userActiveAgo(now, 3*time.Minute)
		if isHere != (want > 0) || ago.Round(time.Second) != want {
			t.Errorf("%q: %v, %v", activeAt, ago, isHere)
		}
	}
}

func TestAFailedMessageIsReportedOnce(t *testing.T) {
	home, chat := t.TempDir(), startChatServer(t)
	if err := tools.SetWebhook(tools.File(home), chat.address); err != nil {
		t.Fatal(err)
	}
	send := func() error {
		return sendNotification(home, strings.NewReader(`{"Kind":"done","Title":"Export ready"}`))
	}
	chat.status = http.StatusNotFound
	if err := send(); err == nil {
		t.Fatal("no error")
	}
	if failure := takeNotifyFailure(home); !strings.Contains(failure, "Export ready") || !strings.Contains(failure, "404") || strings.Contains(failure, "fixture") {
		t.Errorf("failure = %q", failure)
	}
	if failure := takeNotifyFailure(home); failure != "" {
		t.Errorf("reported again: %q", failure)
	}
	chat.status = http.StatusOK
	if err := send(); err != nil || takeNotifyFailure(home) != "" || len(chat.posts) != 2 {
		t.Errorf("err = %v, posts = %q", err, chat.posts)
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
