package vcs

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestContentsAtRefMatchesReadingEachFile(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	contents := map[string][]byte{
		"plain.txt":             []byte("one\ntwo\n"),
		"no-newline.txt":        []byte("one"),
		"empty.txt":             {},
		"binary.bin":            {0, 1, '\n', 255},
		"with space.txt":        []byte("space\n"),
		"ends in missing":       []byte("here\n"),
		"nested/\u00fcnder.txt": []byte("unicode\n"),
	}
	paths := []string{"not there.txt"}
	for name, content := range contents {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, name)
	}
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-m", "contents")

	got, err := (&GitVCS{}).ContentsAtRef("HEAD", paths, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(contents) {
		t.Fatalf("read %d files, want %d", len(got), len(contents))
	}
	for name, want := range contents {
		single, err := ReadFileAtSHA("HEAD", name, dir)
		if err != nil || !bytes.Equal(got[name], want) || !bytes.Equal(single, want) {
			t.Errorf("%q = %q, read alone %q %v, want %q", name, got[name], single, err, want)
		}
	}
}

func TestContentsAtRefRefusesWhatItCannotBatch(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	if err := os.MkdirAll(filepath.Join(dir, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "folder", "file.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, dir, "add", "-A")
	testutil.Git(t, dir, "commit", "-m", "folder")
	for _, tt := range []struct{ name, ref, path string }{
		{"unknown ref", "no-such-ref", "folder/file.txt"},
		{"folder", "HEAD", "folder"},
		{"line break in the name", "HEAD", "a\nb"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := (&GitVCS{}).ContentsAtRef(tt.ref, []string{tt.path}, dir); err == nil {
				t.Fatalf("read %v without an error", got)
			}
		})
	}
}
