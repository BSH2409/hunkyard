package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReplaceFailureKeepsTheTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(filepath.Join(target, "kept"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Replace(target, []byte("new"), 0o600); err == nil {
		t.Fatal("a folder with content was replaced by a file")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("after a failed replacement the folder holds %v, %v", entries, err)
	}
	if err := Replace(filepath.Join(dir, "missing", "target"), nil, 0o600); err == nil {
		t.Fatal("a missing folder was created")
	}
}

func TestReplaceDoesNotFollowALink(t *testing.T) {
	dir := t.TempDir()
	linked, link := filepath.Join(dir, "linked"), filepath.Join(dir, "link")
	if err := os.WriteFile(linked, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("linked", link); err != nil {
		t.Skipf("needs symlinks: %v", err)
	}
	if err := ReplaceDurably(link, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("link = %v, %v; want a regular file", info, err)
	}
	if got, err := os.ReadFile(linked); err != nil || string(got) != "untouched" {
		t.Fatalf("linked file = %q, %v", got, err)
	}
}
