package github

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/BSH2409/hunkyard/internal/session"
)

func TestPostPushReplies_PartialFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake-gh shim is a POSIX shell script; not portable to Windows")
	}

	dir := t.TempDir()
	counter := filepath.Join(dir, "counter")
	if err := os.WriteFile(counter, []byte("0\n"), 0644); err != nil {
		t.Fatalf("write counter: %v", err)
	}

	fakeGH := filepath.Join(dir, "gh")
	script := `#!/bin/sh
COUNTER_FILE="` + counter + `"
n=$(cat "$COUNTER_FILE")
n=$((n + 1))
echo "$n" > "$COUNTER_FILE"
# Drain stdin so the caller's pipe doesn't block.
cat >/dev/null
case "$n" in
  1) echo '{"id": 1001}' ;;
  2) echo "HTTP 500: server error" >&2; exit 1 ;;
  3) echo '{"id": 1003}' ;;
  *) echo '{"id": 9999}' ;;
esac
`
	if err := os.WriteFile(fakeGH, []byte(script), 0755); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}

	origPath := os.Getenv("PATH")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+origPath)

	replies := []ghReplyForPush{
		{ParentGHID: 100, Body: "first reply"},
		{ParentGHID: 200, Body: "second reply (will fail)"},
		{ParentGHID: 300, Body: "third reply"},
	}

	got, _, _ := postPushReplies(ChangeID{Number: 42}, replies)

	k1 := replyKey{ParentGHID: 100, BodyPrefix: truncateStr("first reply", 60)}
	if id, ok := got[k1]; !ok {
		t.Errorf("missing id for reply 1; map=%v", got)
	} else if id != 1001 {
		t.Errorf("reply 1 id = %d, want 1001", id)
	}

	k2 := replyKey{ParentGHID: 200, BodyPrefix: truncateStr("second reply (will fail)", 60)}
	if id, ok := got[k2]; ok {
		t.Errorf("failed reply leaked into replyIDs: parent=200 id=%d", id)
	}

	k3 := replyKey{ParentGHID: 300, BodyPrefix: truncateStr("third reply", 60)}
	if id, ok := got[k3]; !ok {
		t.Errorf("missing id for reply 3 — partial failure aborted the batch; map=%v", got)
	} else if id != 1003 {
		t.Errorf("reply 3 id = %d, want 1003", id)
	}

	if len(got) != 2 {
		t.Errorf("len(replyIDs) = %d, want 2; map=%v", len(got), got)
	}
}

func TestPushDeletedComments_PartialFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake-gh shim is a POSIX shell script; not portable to Windows")
	}

	dir := t.TempDir()
	counter := filepath.Join(dir, "counter")
	if err := os.WriteFile(counter, []byte("0\n"), 0644); err != nil {
		t.Fatalf("write counter: %v", err)
	}

	fakeGH := filepath.Join(dir, "gh")
	script := `#!/bin/sh
COUNTER_FILE="` + counter + `"
n=$(cat "$COUNTER_FILE")
n=$((n + 1))
echo "$n" > "$COUNTER_FILE"
cat >/dev/null
case "$n" in
  1) printf 'HTTP/2 204\n\n' ;;
  2) printf 'HTTP/2 500\n\nserver error\n' >&2; printf 'HTTP/2 500\n\n'; exit 1 ;;
  *) printf 'HTTP/2 204\n\n' ;;
esac
`
	if err := os.WriteFile(fakeGH, []byte(script), 0755); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	hunkyardRoot := filepath.Join(dir, "review")
	if err := os.MkdirAll(hunkyardRoot, 0755); err != nil {
		t.Fatal(err)
	}
	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{},
		PendingRemoteDeletes: []session.RemoteRef{
			{Forge: "github", CommentID: 1001},
			{Forge: "github", CommentID: 1002},
		},
	}
	out, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reviewPathsFor(hunkyardRoot).Review, out, 0644); err != nil {
		t.Fatal(err)
	}

	ctx := pushContext{hunkyardPath: hunkyardRoot, cj: cj}
	drained, failed, authFailed := pushDeletedComments(ctx)
	if authFailed {
		t.Fatal("authFailed = true; want false (no 401 in this scenario)")
	}
	if drained != 1 {
		t.Errorf("drained = %d, want 1", drained)
	}
	if !failed {
		t.Error("failed = false, want true (one DELETE returned 500)")
	}

	data, err := os.ReadFile(reviewPathsFor(hunkyardRoot).Review)
	if err != nil {
		t.Fatal(err)
	}
	var after HunkyardJSON
	if err := json.Unmarshal(data, &after); err != nil {
		t.Fatal(err)
	}
	refs := session.GitHubRemoteDeletes(after)
	if len(refs) != 1 || refs[0].CommentID != 1002 {
		t.Errorf("GitHub remote deletes after = %v, want [1002]", refs)
	}

	if pushShouldExitFailure(0, 0, drained, "", false, failed) {
		t.Error("pushShouldExitFailure = true; want false when a drain succeeded")
	}
	if pushShouldExitFailure(3, 0, 0, "", false, true) {
		t.Error("pushShouldExitFailure = true; want false when posts succeeded")
	}
	if !pushShouldExitFailure(0, 0, 0, "", false, true) {
		t.Error("pushShouldExitFailure = false; want true when nothing succeeded and a delete failed")
	}
}
