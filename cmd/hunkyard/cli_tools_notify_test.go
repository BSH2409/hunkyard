//go:build !windows

package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/tools"
)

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

func TestSwitchingNotifyOnSaysHowToSetAWebhook(t *testing.T) {
	home := claudeHome(t)
	writeClaudeProfile(t, home, ".claude", nil, true)
	if err := switchClaudeTool(home, tools.Notify, true); err != nil {
		t.Fatal(err)
	}
	report := func(asJSON bool) string {
		var out bytes.Buffer
		if !reportTools(&out, os.Stderr, toolsSetup{home}, nil, asJSON) {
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
