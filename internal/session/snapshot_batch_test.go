package session

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

// oneByOneVCS hides the batched calls of the VCS it wraps.
type oneByOneVCS struct{ vcs.VCS }

func TestSnapshotOfManyFilesReadsThemTogether(t *testing.T) {
	root := initTestRepo(t)
	t.Chdir(root)
	t.Setenv("HOME", t.TempDir())
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const changed = 2 * lazyFileThreshold
	for i := range changed {
		write(fmt.Sprintf("file%02d.txt", i), fmt.Sprintf("file %d\nkept\n", i))
	}
	write("renamed-from.txt", strings.Repeat("a line that stays\n", 20))
	write("removed.txt", "gone\n")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-m", "base")
	for i := range changed {
		write(fmt.Sprintf("file%02d.txt", i), fmt.Sprintf("file %d changed\nkept\n", i))
	}
	gitT(t, root, "mv", "renamed-from.txt", "renamed-to.txt")
	gitT(t, root, "rm", "-q", "removed.txt")
	write("zz-new.txt", "new\n")
	write("zz-image.png", "\x00\x01\xff")
	gitT(t, root, "add", "-A")

	trace := filepath.Join(t.TempDir(), "trace")
	capture := func(v vcs.VCS) (ReviewSnapshot, int) {
		t.Helper()
		s, err := NewGitSession(v, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("GIT_TRACE", trace)
		defer func() { _ = os.Unsetenv("GIT_TRACE"); _ = os.Remove(trace) }()
		snapshot, err := s.CaptureReviewSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		log, err := os.ReadFile(trace)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot, strings.Count(string(log), "trace: built-in: git")
	}
	separate, _ := capture(oneByOneVCS{&vcs.GitVCS{}})
	together, commands := capture(&vcs.GitVCS{})
	if len(together.Files) != changed+4 {
		t.Fatalf("captured %d files, want %d", len(together.Files), changed+4)
	}
	if together.ID != separate.ID {
		t.Fatal("reading the files together changed the snapshot")
	}
	if commands > 12 {
		t.Fatalf("the snapshot ran %d git commands for %d files", commands, len(together.Files))
	}
}
