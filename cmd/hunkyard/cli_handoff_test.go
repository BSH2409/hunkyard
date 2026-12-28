//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

func TestHandoffCommandNamesTheFolderOnlyWhereItIsNeeded(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	for _, name := range []string{"HUNKYARD_OWNER_ID", "CODEX_THREAD_ID", "CODEX_SESSION_ID", "CLAUDE_CODE_SESSION_ID", "CLAUDE_SESSION_ID", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(name, "")
	}
	t.Cleanup(vcs.ResetDefaultBranchOnceForTest)
	folder, err := filepath.EvalSymlinks(testutil.InitTestRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	typed := `{"type":"user","cwd":"` + folder + `","message":{"content":"Add a login page"}}` + "\n"
	project := strings.NewReplacer("/", "-", "_", "-", ".", "-").Replace(folder)
	testutil.WriteFile(t, filepath.Join(home, ".claude", "projects", project, "older.jsonl"), typed)
	testutil.WriteFile(t, filepath.Join(home, ".codex", "sessions", "2026", "12", "28", "rollout-2026-12-28T10-00-00-abc.jsonl"),
		`{"type":"session_meta","payload":{"id":"abc","cwd":"`+folder+`","source":"cli"}}`+"\n"+
			`{"type":"event_msg","payload":{"type":"user_message","message":"Add a login page"}}`+"\n")

	for _, c := range []struct {
		name, id, launching, from string
		to, want                  tools.Host
		isJSON, namesFolder       bool
	}{
		{name: "newest", from: folder, want: tools.Claude},
		{name: "chosen", id: "older", from: folder, want: tools.Codex},
		{name: "same host", id: "older", from: folder, to: tools.Claude, want: tools.Claude},
		{name: "from elsewhere", id: "older", from: home, want: tools.Codex, namesFolder: true},
		{name: "JSON", id: "older", from: folder, want: tools.Codex, isJSON: true, namesFolder: true},
		{name: "inside a session", launching: "older", from: folder, want: tools.Codex, namesFolder: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(c.from)
			t.Setenv("CLAUDE_CODE_SESSION_ID", c.launching)
			reply, err := writeHandoff(c.id, c.to, c.isJSON)
			if err != nil {
				t.Fatal(err)
			}
			if reply.To != c.want || strings.HasPrefix(reply.Command, "cd "+folder+" && ") != c.namesFolder || !strings.Contains(reply.Command, string(c.want)+" 'Continue from ~/.hunkyard/handoffs/") {
				t.Errorf("reply = %+v", reply)
			}
			if document, err := os.ReadFile(reply.File); err != nil || !strings.Contains(string(document), "> Add a login page\n") {
				t.Errorf("%s, %v", document, err)
			}
		})
	}
}
