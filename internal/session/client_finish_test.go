package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestClientExitsOnFinish(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping client-exit E2E in short mode")
	}

	binDir := t.TempDir()
	binaryName := "hunkyard"
	if runtime.GOOS == "windows" {
		binaryName = "hunkyard.exe"
	}
	binary := filepath.Join(binDir, binaryName)
	_, testFile, _, _ := runtime.Caller(0)
	moduleRoot := filepath.Clean(filepath.Join(filepath.Dir(testFile), "..", ".."))
	build := exec.Command("go", "build", "-o", binary, "./cmd/hunkyard")
	build.Dir = moduleRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build hunkyard: %v\n%s", err, out)
	}
	if err := os.Chmod(binary, 0o755); err != nil {
		t.Fatalf("chmod hunkyard: %v", err)
	}

	repoDir := t.TempDir()
	gitT(t, repoDir, "init")
	gitT(t, repoDir, "config", "user.email", "test@test.com")
	gitT(t, repoDir, "config", "user.name", "Test")
	gitT(t, repoDir, "checkout", "-b", "main")
	writeFile(t, filepath.Join(repoDir, "doc.md"), "# Hello\n")
	gitT(t, repoDir, "add", ".")
	gitT(t, repoDir, "commit", "-m", "init")
	writeFile(t, filepath.Join(repoDir, "doc.md"), "# Hello\n\nWorld\n")

	// Resolve symlinks so the daemon's session-key computation matches the
	// path the test uses to look up the session file (macOS /var → /private/var).
	resolvedRepo, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		t.Fatalf("eval symlinks repoDir: %v", err)
	}
	homeDir := t.TempDir()
	resolvedHome, err := filepath.EvalSymlinks(homeDir)
	if err != nil {
		t.Fatalf("eval symlinks homeDir: %v", err)
	}

	cmd := exec.Command(binary, "--no-open", "--port", "0")
	cmd.Dir = resolvedRepo
	cmd.Env = clientFinishEnv(t, resolvedHome)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	// On Windows the daemon polls `git status` every second (watch.go) and
	// runs other git/gh subprocesses during diff/PR work. Each child inherits
	// repoDir as its cwd, so each holds a directory handle. terminateProcess
	// on the daemon PID alone leaks any child still in flight, and t.TempDir's
	// RemoveAll then fails with "file in use by another process". The Job
	// Object collects the entire tree (parent client + daemon + every
	// descendant) so we can tear it all down atomically on cleanup. Unix is
	// a no-op — SIGTERM to the daemon is enough there.
	group, err := newProcessGroup()
	if err != nil {
		t.Fatalf("create process group: %v", err)
	}
	t.Cleanup(group.Close)

	if err := group.StartInGroup(cmd); err != nil {
		t.Fatalf("start hunkyard: %v", err)
	}

	entry := waitForDaemonSession(t, resolvedHome, resolvedRepo)
	port := entry.Port

	// This Cleanup runs before the t.TempDir RemoveAll
	// (LIFO ordering: registered after t.TempDir).
	t.Cleanup(func() {
		group.KillAll()
		if entry.PID > 0 {
			if proc, err := os.FindProcess(entry.PID); err == nil {
				_ = terminateProcess(proc)
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					if !processExists(proc) {
						break
					}
					time.Sleep(50 * time.Millisecond)
				}
				if processExists(proc) {
					_ = proc.Kill()
				}
			}
		}
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})

	waitForSessionReady(t, port)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	// Simulate "user clicks Finish review". Poll /api/finish every 250ms:
	// the client subscribes inside handleReviewCycle on its own schedule,
	// and the SSE event is only delivered to subscribers present at fire
	// time. Re-firing until the client exits avoids racing the subscription.
	finishURL := fmt.Sprintf("http://127.0.0.1:%d/api/finish", port)
	deadline := time.After(15 * time.Second)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()

waitLoop:
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("client exited with error: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
			}
			break waitLoop
		case <-tick.C:
			resp, err := http.Post(finishURL, "application/json", strings.NewReader(`{"request_id":"client-finish-test","disposition":"approve","summary":""}`))
			if err != nil {
				continue
			}
			resp.Body.Close()
		case <-deadline:
			t.Fatalf("client did not exit within 15s after repeated /api/finish\nstdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
		}
	}

	out := stdout.String()
	if !strings.Contains(out, `"status":"published"`) || !strings.Contains(out, `"disposition":"approve"`) {
		t.Errorf("stdout should contain approval prompt, got:\n%s\nstderr:\n%s", out, stderr.String())
	}
	if strings.Contains(stderr.String(), "approved: true") {
		t.Error("delivery must not imply feedback handling is complete")
	}
}

func clientFinishEnv(t *testing.T, homeDir string) []string {
	t.Helper()
	src := os.Environ()
	out := make([]string, 0, len(src)+4)
	for _, kv := range src {
		if strings.HasPrefix(kv, "HOME=") {
			continue
		}
		if runtime.GOOS == "windows" && (strings.HasPrefix(kv, "USERPROFILE=") ||
			strings.HasPrefix(kv, "HOMEDRIVE=") || strings.HasPrefix(kv, "HOMEPATH=")) {
			continue
		}
		out = append(out, kv)
	}
	// Skip the startup agent-CLI probes (seconds on a dev box, delaying
	// readiness) and the network update check in the spawned client/daemon.
	// Git mode looks up the branch's PR (`gh auth status`, `gh pr view`);
	// failing stubs keep that off the developer's real gh and the network.
	out = append(out, "HOME="+homeDir, "HUNKYARD_NO_INTEGRATION_CHECK=1", "HUNKYARD_NO_UPDATE_CHECK=1",
		testutil.FailingForgeCLIsPathEnv(t))
	if runtime.GOOS == "windows" {
		out = append(out, "USERPROFILE="+homeDir)
	}
	return out
}

func waitForDaemonSession(t *testing.T, homeDir, cwd string) daemon.SessionEntry {
	t.Helper()
	key := daemon.SessionKey(cwd, "main", nil)
	sessionPath := filepath.Join(homeDir, ".hunkyard", "sessions", key+".json")
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(sessionPath)
		if err == nil {
			var entry daemon.SessionEntry
			if err := json.Unmarshal(data, &entry); err == nil && entry.Port > 0 && entry.PID > 0 {
				return entry
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("daemon did not write session file at %s within 15s", sessionPath)
	return daemon.SessionEntry{}
}

func waitForSessionReady(t *testing.T, port int) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/session", port))
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("daemon /api/session did not return 200 within 15s on port %d", port)
}
