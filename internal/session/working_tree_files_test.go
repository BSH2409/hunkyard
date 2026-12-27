package session

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

func workingTreeSummary(s *Session) string {
	var b strings.Builder
	for _, f := range s.GetSessionInfo().Files {
		fmt.Fprintf(&b, "%s %s +%d -%d\n", f.Status, f.Path, f.Additions, f.Deletions)
	}
	return b.String()
}

// Each extra entry makes the batched diff fail, so every file is diffed alone.
func TestWorkingTreeFilesAgreeAcrossLoads(t *testing.T) {
	symlink := func(t *testing.T, target, link string) {
		t.Helper()
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name     string
		symlinks bool
		extra    string
		add      func(t *testing.T, dir string)
	}{
		{name: "only the rename", add: func(*testing.T, string) {}},
		{name: "committed symlink to a directory", symlinks: true, extra: "link", add: func(t *testing.T, dir string) {
			symlink(t, "pkg", filepath.Join(dir, "link"))
			gitT(t, dir, "add", "link")
			gitT(t, dir, "commit", "-m", "link")
		}},
		{name: "untracked dangling symlink", symlinks: true, extra: "link", add: func(t *testing.T, dir string) {
			symlink(t, "nowhere", filepath.Join(dir, "link"))
		}},
		{name: "file replaced by a symlink", symlinks: true, extra: "plain.go", add: func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "plain.go")); err != nil {
				t.Fatal(err)
			}
			symlink(t, "new.go", filepath.Join(dir, "plain.go"))
		}},
		{name: "added submodule", extra: "sub", add: func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			head := strings.TrimSpace(gitT(t, dir, "rev-parse", "HEAD"))
			gitT(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+head+",sub")
			gitT(t, dir, "commit", "-m", "submodule")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.symlinks && runtime.GOOS == "windows" {
				t.Skip("needs symlinks")
			}
			dir := initTestRepo(t)
			t.Chdir(dir)
			setHome(t, t.TempDir())
			lines := strings.Repeat("// a line\n", 40)
			if err := os.MkdirAll(filepath.Join(dir, "pkg"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, "pkg", "p.go"), "package pkg\n")
			writeFile(t, filepath.Join(dir, "old.go"), lines)
			writeFile(t, filepath.Join(dir, "plain.go"), "package a\n")
			gitT(t, dir, "add", ".")
			gitT(t, dir, "commit", "-m", "base")
			gitT(t, dir, "checkout", "-b", "feature")
			gitT(t, dir, "mv", "old.go", "new.go")
			writeFile(t, filepath.Join(dir, "new.go"), lines+"// one more\n")
			gitT(t, dir, "commit", "-am", "rename")
			tc.add(t, dir)

			s, err := NewGitSession(&vcs.GitVCS{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			s.ReviewDir = filepath.Join(t.TempDir(), "review")
			t.Cleanup(s.QuiesceForTest)
			started := workingTreeSummary(s)
			if !strings.Contains(started, "renamed new.go +1 -0\n") {
				t.Errorf("startup lists\n%swant new.go renamed with one added line", started)
			}
			if tc.extra != "" && !strings.Contains(started, " "+tc.extra+" ") {
				t.Errorf("startup lists\n%swithout %s", started, tc.extra)
			}
			if err := s.RefreshWorkingTree(); err != nil {
				t.Fatal(err)
			}
			if got := workingTreeSummary(s); got != started {
				t.Errorf("Refresh lists\n%sstartup listed\n%s", got, started)
			}
			s.RefreshFileList()
			s.RefreshDiffs()
			if got := workingTreeSummary(s); got != started {
				t.Errorf("a round lists\n%sstartup listed\n%s", got, started)
			}
		})
	}
}

func TestRoundCountsLinesOfNewLazyFile(t *testing.T) {
	dir := initTestRepo(t)
	t.Chdir(dir)
	setHome(t, t.TempDir())
	gitT(t, dir, "checkout", "-b", "feature")
	for i := range lazyFileThreshold + 1 {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("f%02d.go", i)), "a\nb\nc\n")
	}
	s, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.ReviewDir = filepath.Join(t.TempDir(), "review")
	t.Cleanup(s.QuiesceForTest)
	writeFile(t, filepath.Join(dir, "z.go"), "a\nb\nc\n")
	s.RefreshFileList()

	added := s.FileByPathForTest("z.go")
	if added == nil || !added.Lazy || added.LazyAdditions != 3 {
		t.Fatalf("z.go = %+v, want a lazy file with 3 added lines", added)
	}
}

// A late file loads on demand, after the change list was read.
func TestUnreadableLateFileIsCapturedLikeAnEarlyOne(t *testing.T) {
	cases := []struct {
		name     string
		symlinks bool
		add      func(t *testing.T, dir, path string)
		opened   func(t *testing.T, path string)
	}{
		{name: "submodule", add: func(t *testing.T, dir, path string) {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			head := strings.TrimSpace(gitT(t, dir, "rev-parse", "HEAD"))
			gitT(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+head+",zz")
			gitT(t, dir, "commit", "-m", "submodule")
		}},
		{name: "dangling symlink", symlinks: true, add: func(t *testing.T, _, path string) {
			if err := os.Symlink("nowhere", path); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "deleted after opening", add: func(t *testing.T, _, path string) {
			writeFile(t, path, "gone soon\n")
		}, opened: func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.symlinks && runtime.GOOS == "windows" {
				t.Skip("needs symlinks")
			}
			dir := initTestRepo(t)
			t.Chdir(dir)
			setHome(t, t.TempDir())
			gitT(t, dir, "checkout", "-b", "feature")
			for i := range lazyFileThreshold {
				writeFile(t, filepath.Join(dir, fmt.Sprintf("f%02d.go", i)), "a\n")
			}
			late := filepath.Join(dir, "zz")
			tc.add(t, dir, late)
			// The change list puts committed files first.
			gitT(t, dir, "add", "f*.go")
			gitT(t, dir, "commit", "-m", "files")

			s, err := NewGitSession(&vcs.GitVCS{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			s.ReviewDir = filepath.Join(t.TempDir(), "review")
			t.Cleanup(s.QuiesceForTest)
			if f := s.FileByPathForTest("zz"); f == nil || !f.Lazy {
				t.Fatalf("zz = %+v, want a lazy file", f)
			}
			if tc.opened != nil {
				tc.opened(t, late)
			}

			snapshot, err := s.CaptureReviewSnapshot()
			if err != nil {
				t.Fatalf("one unreadable file blocks publishing: %v", err)
			}
			if got := len(snapshot.Files); got != lazyFileThreshold+1 {
				t.Errorf("captured %d files, want %d", got, lazyFileThreshold+1)
			}
			if _, ok := s.GetFileSnapshot("zz"); !ok {
				t.Error("zz cannot be opened, unlike an unreadable early file")
			}
		})
	}
}

func TestLateFileThatComesBackIsRead(t *testing.T) {
	dir := initTestRepo(t)
	path := filepath.Join(dir, "late.go")
	s := &Session{Mode: "git", RepoRoot: dir, Files: []*FileEntry{{Path: "late.go", AbsPath: path, Status: "untracked", FileType: "code", Lazy: true}}}
	if _, ok := s.GetFileSnapshot("late.go"); !ok {
		t.Fatal("a missing late file cannot be opened")
	}
	writeFile(t, path, "back\n")
	s.RefreshFileContent()
	if got := s.FileByPathForTest("late.go").Content; got != "back\n" {
		t.Fatalf("content = %q after the file came back", got)
	}
}
