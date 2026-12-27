package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

// git rev-parse --show-toplevel always
// returns the canonicalized (symlink-resolved) repo root, while the file paths
// a user passes on the command line may travel through a symlink. t.TempDir()
// lives under the /var symlink on macOS but not on Linux CI, so this test
// creates an explicit sibling symlink.
func TestNewSessionFromFiles_SymlinkedRepoRoot(t *testing.T) {
	realDir := t.TempDir()

	linkDir := filepath.Join(filepath.Dir(realDir), "hunkyard-symlink-"+filepath.Base(realDir))
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("cannot create symlink on this platform: %v", err)
	}
	t.Cleanup(func() { os.Remove(linkDir) })

	gitT(t, realDir, "init")
	gitT(t, realDir, "config", "user.email", "test@test.com")
	gitT(t, realDir, "config", "user.name", "Test")
	gitT(t, realDir, "checkout", "-b", "main")
	writeFile(t, filepath.Join(realDir, "plan.md"), "# Plan\n")
	writeFile(t, filepath.Join(realDir, "main.go"), "package main\n")
	gitT(t, realDir, "add", "-A")
	gitT(t, realDir, "commit", "-m", "init")

	// Confirm the symlink actually diverges from its target. On a filesystem
	// where the temp dir is already canonical (no /var symlink), there is
	// nothing to regress, so skip rather than pass vacuously.
	resolvedReal, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatalf("EvalSymlinks(realDir): %v", err)
	}
	resolvedLink, err := filepath.EvalSymlinks(linkDir)
	if err != nil {
		t.Fatalf("EvalSymlinks(linkDir): %v", err)
	}
	if resolvedLink != resolvedReal {
		t.Fatalf("symlink does not resolve to real dir: %q vs %q", resolvedLink, resolvedReal)
	}

	origDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(linkDir); err != nil {
		t.Fatalf("Chdir(linkDir): %v", err)
	}
	t.Cleanup(func() { os.Chdir(origDir) })

	vcs.SetDefaultBranchOverride("main")
	t.Cleanup(func() { vcs.SetDefaultBranchOverride("") })

	planThroughLink := filepath.Join(linkDir, "plan.md")
	mainThroughLink := filepath.Join(linkDir, "main.go")

	session, err := NewSessionFromFiles([]string{planThroughLink, mainThroughLink}, nil)
	if err != nil {
		t.Fatalf("NewSessionFromFiles: %v", err)
	}

	seen := make(map[string]int)
	for _, f := range session.Files {
		seen[f.Path]++
	}
	for path, n := range seen {
		if n > 1 {
			t.Errorf("file %q listed %d times; want exactly 1 (duplicate-entry regression)", path, n)
		}
	}
	if len(session.Files) != 2 {
		t.Fatalf("files = %d, want 2 (plan.md, main.go)", len(session.Files))
	}

	wantPaths := map[string]bool{"plan.md": false, "main.go": false}
	for _, f := range session.Files {
		if filepath.IsAbs(f.Path) {
			t.Errorf("file path %q is absolute; want repo-relative (symlink divergence leaked into the session)", f.Path)
		}
		if strings.HasPrefix(f.Path, "../") || strings.Contains(f.Path, "/../") {
			t.Errorf("file path %q contains parent hops; canonicalization did not normalize the symlink", f.Path)
		}
		if _, ok := wantPaths[f.Path]; ok {
			wantPaths[f.Path] = true
		}
	}
	for path, found := range wantPaths {
		if !found {
			t.Errorf("expected repo-relative file %q in session, not present", path)
		}
	}

	if session.RepoRoot != resolvedReal {
		t.Errorf("RepoRoot = %q, want canonical %q", session.RepoRoot, resolvedReal)
	}
}
