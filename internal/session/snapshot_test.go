package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

func repositoryInventory(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(filepath.Join(root, ".git"), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[relative] = computeFileHash(content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

type changingSnapshotVCS struct {
	vcs.VCS
	change func()
}

func (v *changingSnapshotVCS) FileContentAtRef(_, _, _ string) (string, error) {
	v.change()
	return "base\n", nil
}

func TestSnapshotConcurrentEdits(t *testing.T) {
	s := &Session{ReviewRound: 1, BaseRef: "base", Files: []*FileEntry{{Path: "changing.go", Status: "modified", Content: "initial\n"}}}
	attempts := 0
	s.VCS = &changingSnapshotVCS{change: func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		attempts++
		s.Files[0].Content = strings.Repeat("changed", attempts)
	}}
	if _, err := s.CaptureReviewSnapshot(); err == nil || !strings.Contains(err.Error(), "changing.go") {
		t.Fatal("continuously changing view was accepted")
	}
	if attempts != 3 {
		t.Fatalf("snapshot attempted %d times, want 3", attempts)
	}
}

func TestSnapshotGitModesSymlinkAndSubmodule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires executable bits and symlink privileges")
	}
	root := initTestRepo(t)
	base := gitT(t, root, "rev-parse", "HEAD")
	for name, content := range map[string][]byte{"script.sh": []byte("#!/bin/sh\n"), "binary.bin": {0, 1, 2, 255}} {
		if err := os.WriteFile(filepath.Join(root, name), content, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("README.md", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "add", ".")
	gitT(t, root, "update-index", "--add", "--cacheinfo", "160000,"+base+",module")
	gitT(t, root, "commit", "-m", "mode and object fixture")
	head := gitT(t, root, "rev-parse", "HEAD")
	s := &Session{Mode: "git", VCS: &vcs.GitVCS{}, RepoRoot: root, ReviewRound: 1, Focus: Focus{Kind: FocusRange, BaseSHA: base, HeadSHA: head}, Files: []*FileEntry{{Path: "script.sh", Status: "added"}, {Path: "link", Status: "added"}, {Path: "module", Status: "added"}, {Path: "binary.bin", Status: "added"}}}
	snapshot, err := s.CaptureReviewSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"100755", "120000", "160000"} {
		if !bytes.Contains(snapshot.RawChanges, []byte(mode)) {
			t.Fatalf("snapshot lost Git mode %s", mode)
		}
	}
	if !bytes.Contains(snapshot.RawChanges, []byte(base)) {
		t.Fatal("submodule commit identity missing")
	}
}

func TestSnapshotPreservesPartialStaging(t *testing.T) {
	root := initTestRepo(t)
	t.Chdir(root)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_OPTIONAL_LOCKS", "0")
	path := filepath.Join(root, "README.md")
	if err := os.WriteFile(path, []byte("# Staged\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "add", "README.md")
	stagedOID := gitT(t, root, "rev-parse", ":README.md")
	if err := os.WriteFile(path, []byte("# Working\n"), 0600); err != nil {
		t.Fatal(err)
	}
	before := repositoryInventory(t, root)
	s, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.CaptureReviewSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(snapshot.StagedChanges, []byte(stagedOID)) || string(snapshot.Files[0].Content) != "# Working\n" {
		t.Fatal("snapshot conflated staged and working bytes")
	}
	if !reflect.DeepEqual(before, repositoryInventory(t, root)) {
		t.Fatal("capturing a partial stage changed the index or object store")
	}
}

func TestSnapshotNoRepositoryWrites(t *testing.T) {
	root := initTestRepo(t)
	t.Chdir(root)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_OPTIONAL_LOCKS", "0")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Modified\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "untracked.go"), []byte("package local\n"), 0600); err != nil {
		t.Fatal(err)
	}
	before := repositoryInventory(t, root)
	s, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.CaptureReviewSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.ID == "" || len(snapshot.Files) != 2 || string(snapshot.Files[0].Content) != "# Modified\n" {
		t.Fatal("snapshot did not capture displayed content")
	}
	dir := t.TempDir()
	if err := SaveReviewSnapshot(dir, snapshot); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, repositoryInventory(t, root)) {
		t.Fatal("review mutated Git state or object inventory")
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Changed after snapshot\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if string(snapshot.Files[0].Content) != "# Modified\n" {
		t.Fatal("snapshot changed with the working tree")
	}
	if err := SaveReviewSnapshot(dir, snapshot); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotOfFilesOutsideTheRepository(t *testing.T) {
	repository := testutil.InitTestRepo(t)
	testutil.Git(t, repository, "checkout", "-b", "feature")
	testutil.WriteFile(t, filepath.Join(repository, "tracked.md"), "# Tracked\n")
	testutil.Git(t, repository, "add", ".")
	testutil.Git(t, repository, "commit", "-m", "Add tracked document")
	testutil.WriteFile(t, filepath.Join(repository, "tracked.md"), "# Edited\n")
	t.Chdir(repository)

	outside := t.TempDir()
	notes := filepath.Join(outside, "current.md")
	testutil.WriteFile(t, notes, "# Notes\n")

	for name, open := range map[string]func() (*Session, error){
		"document": func() (*Session, error) { return NewSessionFromFiles([]string{notes}, nil) },
		"document beside a tracked file": func() (*Session, error) {
			return NewSessionFromFiles([]string{filepath.Join(repository, "tracked.md"), notes}, nil)
		},
		"plan": func() (*Session, error) {
			s, err := NewSessionFromFiles([]string{notes}, nil)
			if err == nil {
				ApplyPlanOverrides(s, outside, "notes")
			}
			return s, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := open()
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := s.CaptureReviewSnapshot()
			if err != nil {
				t.Fatal(err)
			}
			contents := map[string]bool{}
			for _, file := range snapshot.Files {
				contents[string(file.Content)] = true
			}
			if !contents["# Notes\n"] {
				t.Fatalf("snapshot files = %+v, want the notes", snapshot.Files)
			}
			tracked := len(s.Files) > 1
			if hasGitChanges := bytes.Contains(snapshot.RawChanges, []byte("tracked.md")); hasGitChanges != tracked {
				t.Fatalf("raw changes = %q, tracked file reviewed: %v", snapshot.RawChanges, tracked)
			}
		})
	}
}

func TestSnapshotCases(t *testing.T) {
	s := &Session{ReviewRound: 1, Files: []*FileEntry{
		{Path: "renamed.txt", OldPath: "old.txt", Status: "renamed", Content: "a\r\nb\r\n"},
		{Path: "deleted.txt", Status: "deleted"},
		{Path: "binary.bin", Status: "added", Content: string([]byte{0, 1, 2, 0xff})},
	}}
	first, err := s.CaptureReviewSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CaptureReviewSnapshot()
	if err != nil || first.ID != second.ID {
		t.Fatal("unchanged view changed identity")
	}
	byPath := map[string]ReviewSnapshotFile{}
	for _, file := range first.Files {
		byPath[file.Path] = file
		if file.ContentID != fileHash(file.Content) {
			t.Fatal("content identity differs from comment content hash")
		}
	}
	if byPath["renamed.txt"].OldPath != "old.txt" || byPath["deleted.txt"].Status != "deleted" || !bytes.Equal(byPath["binary.bin"].Content, []byte(s.Files[2].Content)) {
		t.Fatal("snapshot lost rename/deletion/binary bytes")
	}
	dir := t.TempDir()
	if err := SaveReviewSnapshot(dir, first); err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(filepath.Join(dir, "review-snapshots", first.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var restored ReviewSnapshot
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored, first) {
		t.Fatal("persisted snapshot lost binary or diff content")
	}
	s.mu.Lock()
	s.Files[0].Content = "changed"
	s.mu.Unlock()
	changed, err := s.CaptureReviewSnapshot()
	if err != nil || changed.ID == first.ID {
		t.Fatal("changed content retained snapshot identity")
	}
}

func TestRealSessionsPreserveBinaryChanges(t *testing.T) {
	root := initTestRepo(t)
	t.Chdir(root)
	t.Setenv("HOME", t.TempDir())
	files := map[string][]byte{"image.png": {0, 1, 255}, "data.bin": {0, 254}, "drawing.svg": []byte("<svg><title>source</title></svg>\n")}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(s *Session) {
		t.Helper()
		snapshot, err := s.CaptureReviewSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Files) != len(files) {
			t.Fatalf("review omitted files: %#v", snapshot.Files)
		}
		for _, file := range snapshot.Files {
			if !bytes.Equal(file.Content, files[file.Path]) {
				t.Fatalf("lost bytes for %s", file.Path)
			}
			view, ok := s.GetFileSnapshot(file.Path)
			if !ok {
				t.Fatal("missing file", file.Path)
			}
			if file.Path == "drawing.svg" {
				if view["file_type"] != "code" || view["content"] != string(files[file.Path]) {
					t.Fatal("SVG must remain reviewable source", view)
				}
			} else {
				if view["file_type"] != "binary" || view["content"] != "" {
					t.Fatal("binary bytes exposed as text", view)
				}
				diff, ok := s.GetFileDiffSnapshot(file.Path, false)
				if !ok || len(diff["hunks"].([]vcs.DiffHunk)) != 0 {
					t.Fatal("binary diff rendered as text", diff)
				}
			}
		}
	}
	s, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(s)
	base := gitT(t, root, "rev-parse", "HEAD")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-m", "binary changes")
	s, err = NewRangeSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetFocus(Focus{Kind: FocusRange, BaseSHA: base, HeadSHA: gitT(t, root, "rev-parse", "HEAD")}); err != nil {
		t.Fatal(err)
	}
	check(s)
}

func TestRangeSessionDoesNotScanTheWorkingTree(t *testing.T) {
	root := initTestRepo(t)
	setHome(t, t.TempDir())
	t.Chdir(root)
	base := gitT(t, root, "rev-parse", "HEAD")
	gitT(t, root, "checkout", "-qb", "feature")
	writeFile(t, filepath.Join(root, "README.md"), "# Updated\n")
	gitT(t, root, "commit", "-qam", "range change")
	head := gitT(t, root, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(root, "README.md"), "# Not committed\n")
	calls := gitCalls(t)
	s, err := NewRangeSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetFocus(Focus{Kind: FocusRange, BaseSHA: base, HeadSHA: head}); err != nil {
		t.Fatal(err)
	}
	for _, call := range calls() {
		if strings.Contains(call, "ls-files") || strings.Contains(call, "status") && !strings.Contains(call, "name-status") {
			t.Errorf("scanned the working tree: git %s", call)
		}
	}
	if s.Branch != "feature" || s.BaseBranchName != "main" || s.compareBaseRef != base || len(s.Files) != 1 {
		t.Fatalf("branch %q, base %q at %q, %d files", s.Branch, s.BaseBranchName, s.compareBaseRef, len(s.Files))
	}
}

func TestCommitRangeRemainsAvailableWithGitFilters(t *testing.T) {
	root := initTestRepo(t)
	t.Chdir(root)
	t.Setenv("HOME", t.TempDir())
	base := gitT(t, root, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(root, "README.md"), "# Updated\n")
	gitT(t, root, "add", "README.md")
	gitT(t, root, "commit", "-m", "range change")
	writeFile(t, filepath.Join(root, ".gitattributes"), "README.md filter=lfs\n")
	if _, err := NewGitSession(&vcs.GitVCS{}, nil); err == nil {
		t.Fatal("dirty filtered comparison accepted")
	}
	if _, err := NewSessionFromFiles([]string{"README.md"}, nil); err == nil {
		t.Fatal("file-mode filtered comparison accepted")
	}
	s, err := NewRangeSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetFocus(Focus{Kind: FocusRange, BaseSHA: base, HeadSHA: gitT(t, root, "rev-parse", "HEAD")}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.CaptureReviewSnapshot()
	if err != nil || len(snapshot.Files) != 1 || string(snapshot.Files[0].Content) != "# Updated\n" {
		t.Fatal("raw commit comparison unavailable", snapshot, err)
	}
}

func TestNewBinaryFileWithoutAKnownExtensionHasNoLines(t *testing.T) {
	dir := initTestRepo(t)
	t.Chdir(dir)
	setHome(t, t.TempDir())
	gitT(t, dir, "checkout", "-b", "feature")
	const program = "\x7fELF\x00\x01\nlooks\nlike\nlines\n"
	const count = lazyFileThreshold + 3
	writeFile(t, filepath.Join(dir, "committed"), program)
	gitT(t, dir, "add", "committed")
	gitT(t, dir, "commit", "-m", "Add a program")
	writeFile(t, filepath.Join(dir, "staged.parquet"), program)
	gitT(t, dir, "add", "staged.parquet")
	for i := range count - 2 {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("untracked%02d", i)), program)
	}

	check := func(view string, files []SessionFileInfo, want int) {
		t.Helper()
		if len(files) != want {
			t.Errorf("%s lists %d files, want %d", view, len(files), want)
		}
		for _, f := range files {
			if f.FileType != "binary" || f.Additions != 0 {
				t.Errorf("%s: %s is %s with %d added lines (lazy %v)", view, f.Path, f.FileType, f.Additions, f.Lazy)
			}
		}
	}
	s, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.ReviewDir = filepath.Join(t.TempDir(), "review")
	t.Cleanup(s.QuiesceForTest)
	check("the review", s.GetSessionInfo().Files, count)
	check("Unstaged", s.GetSessionInfoScoped(context.Background(), "unstaged", "").Files, count-2)
	check("Staged", s.GetSessionInfoScoped(context.Background(), "staged", "").Files, 1)
	for _, f := range s.GetSessionInfo().Files {
		snapshot, _ := s.GetFileSnapshot(f.Path)
		diff, _ := s.GetFileDiffSnapshot(f.Path, false)
		if hunks, _ := diff["hunks"].([]vcs.DiffHunk); snapshot["content"] != "" || len(hunks) != 0 {
			t.Errorf("%s is sent as text: %q, %d hunks", f.Path, snapshot["content"], len(hunks))
		}
	}

	for scope, path := range map[string]string{"staged": "staged.parquet", "unstaged": "untracked00"} {
		if diff, _ := s.GetFileDiffSnapshotScoped(path, scope, "", false); diff["content"] != "" {
			t.Errorf("%s sends %q", scope, diff["content"])
		}
	}

	writeFile(t, filepath.Join(dir, "untracked00"), "a script\n")
	s.mu.Lock()
	s.rereadFileContents(true)
	s.mu.Unlock()
	if f := s.FileByPathForTest("untracked00"); f == nil || f.FileType != "code" {
		t.Errorf("a file that became text is %+v", f)
	}
}
