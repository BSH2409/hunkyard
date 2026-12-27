package github

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/session"
)

func TestRunPushLive_AuthRotationMidPush(t *testing.T) {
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
  1) echo '{"id": 9001}' ;;
  *) echo 'gh: HTTP 401: Bad credentials' >&2; exit 4 ;;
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
	cj := session.HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"a.go": {
				Status: "modified",
				Comments: []session.Comment{
					{
						ID: "c1", StartLine: 1, EndLine: 1, Body: "parent 1",
						GitHubID: 100, LastPushedBodyHash: bodyHashAtPush("parent 1"),
						Replies: []session.Reply{{ID: "r1", Body: "first reply"}},
					},
					{
						ID: "c2", StartLine: 2, EndLine: 2, Body: "parent 2",
						GitHubID: 200, LastPushedBodyHash: bodyHashAtPush("parent 2"),
						Replies: []session.Reply{{ID: "r2", Body: "second reply"}},
					},
					{
						ID: "c3", StartLine: 3, EndLine: 3, Body: "parent 3",
						GitHubID: 300, LastPushedBodyHash: bodyHashAtPush("parent 3"),
						Replies: []session.Reply{{ID: "r3", Body: "third reply"}},
					},
				},
			},
		},
	}
	writeHunkyardFile(t, hunkyardRoot, cj)

	ctx := pushContext{prNumber: 42, hunkyardPath: hunkyardRoot, cj: cj}

	stderr := captureStderr(t, func() {
		code := runPushLive(ctx, pushBuckets{})
		if code == 0 {
			t.Errorf("runPushLive exit code = 0; want non-zero on auth failure")
		}
	})

	if !strings.Contains(stderr, "Pushed 1 of 3") {
		t.Errorf("stderr missing 'Pushed 1 of 3'; got:\n%s", stderr)
	}
	if !strings.Contains(stderr, "gh auth refresh") {
		t.Errorf("stderr missing recovery hint 'gh auth refresh'; got:\n%s", stderr)
	}

	if got := readCounter(t, counter); got != 2 {
		t.Errorf("fake gh invocation count = %d; want 2 (1 success + 1 401, then abort)", got)
	}

	after := readHunkyardFile(t, hunkyardRoot)
	got := replyIDsByLocalID(after, "a.go")
	if got["r1"] != 9001 {
		t.Errorf("r1.GitHubID = %d, want 9001 (successful post)", got["r1"])
	}
	if got["r2"] != 0 {
		t.Errorf("r2.GitHubID = %d, want 0 (auth-failed, must retry)", got["r2"])
	}
	if got["r3"] != 0 {
		t.Errorf("r3.GitHubID = %d, want 0 (never attempted, must retry)", got["r3"])
	}

	if err := os.WriteFile(counter, []byte("0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	healthy := `#!/bin/sh
COUNTER_FILE="` + counter + `"
n=$(cat "$COUNTER_FILE")
n=$((n + 1))
echo "$n" > "$COUNTER_FILE"
cat >/dev/null
echo '{"id": '"$((9000 + n + 1))"'}'
`
	if err := os.WriteFile(fakeGH, []byte(healthy), 0755); err != nil {
		t.Fatal(err)
	}

	ctx2 := pushContext{prNumber: 42, hunkyardPath: hunkyardRoot, cj: after}
	_ = captureStderr(t, func() {
		if code := runPushLive(ctx2, pushBuckets{}); code != 0 {
			t.Errorf("second runPushLive exit code = %d; want 0", code)
		}
	})

	if got := readCounter(t, counter); got != 2 {
		t.Errorf("retry posted %d replies; want 2 (only r2 and r3)", got)
	}

	final := readHunkyardFile(t, hunkyardRoot)
	finalIDs := replyIDsByLocalID(final, "a.go")
	if finalIDs["r1"] != 9001 {
		t.Errorf("r1.GitHubID changed to %d on retry; must remain 9001 (no re-post)", finalIDs["r1"])
	}
	if finalIDs["r2"] == 0 || finalIDs["r3"] == 0 {
		t.Errorf("retry left replies unposted: r2=%d r3=%d", finalIDs["r2"], finalIDs["r3"])
	}
}

func writeHunkyardFile(t *testing.T, hunkyardRoot string, cj session.HunkyardJSON) {
	t.Helper()
	out, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	path := session.ReviewPathsFor(hunkyardRoot).Review
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0644); err != nil {
		t.Fatalf("write review file: %v", err)
	}
}

func readHunkyardFile(t *testing.T, hunkyardRoot string) session.HunkyardJSON {
	t.Helper()
	data, err := os.ReadFile(session.ReviewPathsFor(hunkyardRoot).Review)
	if err != nil {
		t.Fatalf("read review file: %v", err)
	}
	var cj session.HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatalf("unmarshal review file: %v", err)
	}
	return cj
}

func replyIDsByLocalID(cj session.HunkyardJSON, path string) map[string]int64 {
	out := make(map[string]int64)
	for _, c := range cj.Files[path].Comments {
		for _, r := range c.Replies {
			out[r.ID] = r.GitHubID
		}
	}
	return out
}

func readCounter(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read counter: %v", err)
	}
	s := strings.TrimSpace(string(data))
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}
