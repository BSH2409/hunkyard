package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/feedback"
)

// The review daemon ends itself after an approval, with or without a client
// attached, and keeps the review's feedback for the agent. This runs the real
// binary.
func TestDaemonClosesAfterApproval(t *testing.T) {
	if testing.Short() {
		t.Skip("compiled CLI daemon lifecycle")
	}
	_, file, _, _ := runtime.Caller(0)
	module := filepath.Clean(filepath.Join(filepath.Dir(file), "../.."))
	binary := filepath.Join(t.TempDir(), "hunkyard")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", "build", "-o", binary, "./cmd/hunkyard")
	build.Dir = module
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, output)
	}
	for _, tc := range []struct {
		name string
		// launch: the review command is waiting when the approval lands;
		// await: only `feedback await` is; none: nobody is.
		waiter      string
		openComment bool
		// handle: the agent acknowledges the approval (it closes within the
		// settle time); otherwise the grace (1s here) closes it.
		handle      bool
		wantPending int
		// then: "deliver" reopens the review to deliver the queued approval
		// (it closes again once acknowledged); "new round" reopens a handled
		// approval for another round (it stays open).
		then string
	}{
		{name: "approved while the launch waits, agent handles it", waiter: "launch", handle: true},
		{name: "approved while an await waits, agent handles it, then a new round", waiter: "await", handle: true, then: "new round"},
		{name: "approved with no client attached, then reopened to deliver it", waiter: "none", wantPending: 1, then: "deliver"},
		{name: "approved with an open comment, no client", waiter: "none", openComment: true, wantPending: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Not t.TempDir: a daemon given this home on Windows leaves profile
			// folders that cannot be removed, and removing it is not under test.
			home, err := os.MkdirTemp("", "hunkyard-approval-close-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(home) })
			repo := initTestRepo(t)
			writeFile(t, filepath.Join(repo, "doc.md"), "# Review me\n")
			gitT(t, repo, "add", "doc.md")
			gitT(t, repo, "commit", "-m", "review fixture")
			writeFile(t, filepath.Join(repo, "doc.md"), "# Review me\n\nChanged\n")
			env := append(clientFinishEnv(t, home), "HUNKYARD_OWNER_ID=claude:approval-close", "HUNKYARD_PREFERENCES_HOME="+filepath.Join(home, "agents"))
			if !tc.handle {
				env = append(env, "HUNKYARD_TEST_MODE=1", "HUNKYARD_APPROVAL_GRACE_SECONDS=1")
			}
			command := func(args ...string) []byte {
				t.Helper()
				cmd := exec.Command(binary, args...)
				cmd.Dir, cmd.Env = repo, env
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				if err := cmd.Run(); err != nil {
					t.Fatalf("hunkyard %s: %v %s %s", strings.Join(args, " "), err, stdout.String(), stderr.String())
				}
				return stdout.Bytes()
			}
			// "launch": the review command starts the daemon and the approval
			// lands inside its 45s wait. Otherwise the daemon runs alone, as it
			// does once the review command has returned pending.
			args := []string{"_serve", "--no-open", "--port", "0"}
			if tc.waiter == "launch" {
				args = args[1:]
			}
			launch := exec.Command(binary, args...)
			launch.Dir, launch.Env = repo, env
			var launchOut bytes.Buffer
			launch.Stdout = &launchOut
			if err := launch.Start(); err != nil {
				t.Fatal(err)
			}
			launched := make(chan error, 1)
			go func() { launched <- launch.Wait() }()
			var entry daemon.SessionEntry
			key := ""
			pollHost(t, func() bool {
				files, _ := os.ReadDir(filepath.Join(home, ".hunkyard", "sessions"))
				for _, f := range files {
					if strings.HasSuffix(f.Name(), ".json") {
						data, _ := os.ReadFile(filepath.Join(home, ".hunkyard", "sessions", f.Name()))
						if json.Unmarshal(data, &entry) == nil && entry.PID > 0 {
							key = strings.TrimSuffix(f.Name(), ".json")
							return true
						}
					}
				}
				return false
			})
			daemonProc, _ := os.FindProcess(entry.PID)
			t.Cleanup(func() {
				_ = daemonProc.Kill()
				_ = launch.Process.Kill()
			})
			waitForSessionReady(t, entry.Port)
			post := func(path string, value any) {
				t.Helper()
				body, _ := json.Marshal(value)
				resp, err := http.Post(entry.ConnURL()+path, "application/json", bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode/100 != 2 {
					t.Fatalf("POST %s: %d", path, resp.StatusCode)
				}
			}
			if tc.openComment {
				post("/api/file/comments?path=doc.md", map[string]any{"start_line": 1, "end_line": 1, "body": "Still open."})
			}
			var waiter *exec.Cmd
			var waiterOut bytes.Buffer
			waited := make(chan error, 1)
			if tc.waiter == "await" {
				waiter = exec.Command(binary, "feedback", "await", "--session", key, "--json")
				waiter.Dir, waiter.Env, waiter.Stdout = repo, env, &waiterOut
				if err := waiter.Start(); err != nil {
					t.Fatal(err)
				}
				go func() { waited <- waiter.Wait() }()
				time.Sleep(500 * time.Millisecond)
			}
			post("/api/finish", map[string]any{"request_id": "approve", "disposition": "approve"})
			var approval []byte
			switch tc.waiter {
			case "launch":
				if err := <-launched; err != nil {
					t.Fatalf("launch: %v", err)
				}
				approval = launchOut.Bytes()
			case "await":
				if err := <-waited; err != nil {
					t.Fatalf("await: %v", err)
				}
				approval = waiterOut.Bytes()
			}
			if tc.waiter != "none" && !bytes.Contains(approval, []byte(`"disposition":"approve"`)) {
				t.Fatalf("the waiting client did not get the approval: %s", approval)
			}
			if tc.handle {
				var result struct {
					Batches []feedback.Batch `json:"batches"`
				}
				if err := json.Unmarshal(approval, &result); err != nil || len(result.Batches) != 1 {
					t.Fatalf("approval: %s %v", approval, err)
				}
				command("feedback", "ack", "--session", key, "--batch", result.Batches[0].ID, "--json")
			}
			// The daemon exits by itself: settle after the ack, or the 1s grace.
			waitGone(t, entry.PID, 20*time.Second)
			if conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", entry.Port), time.Second); err == nil {
				conn.Close()
				t.Fatal("the daemon's port still accepts connections")
			}
			if _, err := os.Stat(filepath.Join(home, ".hunkyard", "sessions", key+".json")); !os.IsNotExist(err) {
				t.Fatalf("session file left behind: %v", err)
			}
			reviewDir := filepath.Join(home, ".hunkyard", "reviews", key)
			if _, err := os.Stat(filepath.Join(reviewDir, "paused.json")); !os.IsNotExist(err) {
				t.Fatal("a closed review was recorded as paused")
			}
			// Published feedback is durable: cleanup_on_approve (on by default)
			// keeps the folder that holds it, and a review with an open comment
			// keeps its review file.
			if _, err := os.Stat(filepath.Join(reviewDir, "feedback", "state.json")); err != nil {
				t.Fatalf("the feedback queue did not survive the close: %v", err)
			}
			if tc.openComment {
				data, err := os.ReadFile(filepath.Join(reviewDir, "review.json"))
				if err != nil || !bytes.Contains(data, []byte("Still open.")) {
					t.Fatalf("review file with the open comment was not kept: %v %s", err, data)
				}
			}
			want := fmt.Sprintf(`"pending":%d`, tc.wantPending)
			if out := command("feedback", "await", "--session", key, "--json"); !bytes.Contains(out, []byte(`"status":"closed"`)) || !bytes.Contains(out, []byte(want)) {
				t.Fatalf("await on the closed review: %s, want closed with %s", out, want)
			}
			switch tc.then {
			case "deliver":
				// The review has no comments, so no review.json: the closed
				// record lets --session reopen it. The reopened daemon gets the
				// default grace, so only the acknowledgment closes it.
				var defaultEnv []string
				for _, kv := range env {
					if !strings.HasPrefix(kv, "HUNKYARD_APPROVAL_GRACE_SECONDS=") {
						defaultEnv = append(defaultEnv, kv)
					}
				}
				env = defaultEnv
				out := command("--session", key, "--no-open", "--port", "0")
				var result struct {
					Batches []feedback.Batch `json:"batches"`
				}
				if err := json.Unmarshal(out, &result); err != nil || len(result.Batches) != 1 || result.Batches[0].Disposition != "approve" {
					t.Fatalf("reopened review did not deliver the queued approval: %s %v", out, err)
				}
				reopened := readSessionEntry(t, home, key)
				t.Cleanup(func() { killPID(reopened.PID) })
				command("feedback", "ack", "--session", key, "--batch", result.Batches[0].ID, "--json")
				waitGone(t, reopened.PID, 20*time.Second)
			case "new round":
				next := exec.Command(binary, "--session", key, "--no-open", "--port", "0")
				next.Dir, next.Env = repo, env
				if err := next.Start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = next.Process.Kill(); _, _ = next.Process.Wait() })
				var reopened daemon.SessionEntry
				pollHost(t, func() bool {
					data, err := os.ReadFile(filepath.Join(home, ".hunkyard", "sessions", key+".json"))
					return err == nil && json.Unmarshal(data, &reopened) == nil && reopened.PID > 0
				})
				t.Cleanup(func() { killPID(reopened.PID) })
				// Well past the settle time, the new round keeps it open.
				time.Sleep(8 * time.Second)
				if !processAlive(reopened.PID) {
					t.Fatal("a new round after the approval was cut off")
				}
			}
		})
	}
}

func readSessionEntry(t *testing.T, home, key string) daemon.SessionEntry {
	t.Helper()
	var entry daemon.SessionEntry
	data, err := os.ReadFile(filepath.Join(home, ".hunkyard", "sessions", key+".json"))
	if err != nil || json.Unmarshal(data, &entry) != nil {
		t.Fatalf("session entry for %s: %v", key, err)
	}
	return entry
}

func waitGone(t *testing.T, pid int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for processAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if processAlive(pid) {
		t.Fatalf("daemon %d is still running", pid)
	}
}

// killPID ends the process and waits for it to go, so it holds no file of
// the test's folders when they are removed.
func killPID(pid int) {
	if proc, err := os.FindProcess(pid); err == nil {
		_ = proc.Kill()
	}
	for deadline := time.Now().Add(5 * time.Second); processAlive(pid) && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
}

func processAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return daemon.ProcessExists(proc)
}
