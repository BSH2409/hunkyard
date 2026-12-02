package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/feedback"
)

func TestComponentSourcesRejectUnusableLocations(t *testing.T) {
	repo := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.js")
	for _, file := range []string{filepath.Join(repo, "app.js"), outside} {
		if err := os.WriteFile(file, []byte("render();\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(repo, ".hunkyard"), 0700); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outside, filepath.Join(repo, "outside-link.js")) // Windows may require symlink privileges.
	manifest := `{
		"Button": {"path":"app.js","line":1},
		"ZeroLine": {"path":"app.js","line":0},
		"NegativeLine": {"path":"app.js","line":-1},
		"PastEnd": {"path":"app.js","line":42},
		"Missing": {"path":"missing.js","line":1},
		"Directory": {"path":".hunkyard","line":1},
		"Traversal": {"path":"../app.js","line":1},
		"Absolute": {"path":"/app.js","line":1},
		"WindowsPath": {"path":"C:\\app.js","line":1},
		"OutsideLink": {"path":"outside-link.js","line":1},
		"../InvalidKey": {"path":"app.js","line":1}
	}`
	if err := os.WriteFile(filepath.Join(repo, componentSourceManifest), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	sources := openComponentSources(repo)
	if sources == nil {
		t.Fatal("manifest did not load")
	}
	defer sources.root.Close()
	if got, want := sources.resolve("Button"), (feedback.ComponentSource{Component: "Button", Path: "app.js", Line: 1}); got != want {
		t.Errorf("source = %+v, want %+v", got, want)
	}
	for _, key := range []string{"", "Unknown", "ZeroLine", "NegativeLine", "Missing", "Directory", "Traversal", "Absolute", "WindowsPath", "OutsideLink", "../InvalidKey"} {
		if got := sources.resolve(key); got != (feedback.ComponentSource{}) {
			t.Errorf("unusable mapping %q returned %+v", key, got)
		}
	}
	if excerpt, ok := sources.excerpt("Button"); !ok || excerpt.StartLine != 1 || len(excerpt.Lines) != 1 || excerpt.Lines[0] != "render();" {
		t.Errorf("excerpt = %+v, available = %t", excerpt, ok)
	}
	if excerpt, ok := sources.excerpt("PastEnd"); ok {
		t.Errorf("line past the end returned %+v", excerpt)
	}
	if err := os.Remove(filepath.Join(repo, "app.js")); err != nil {
		t.Fatal(err)
	}
	if got := sources.resolve("Button"); got != (feedback.ComponentSource{}) {
		t.Errorf("removed file still returned %+v", got)
	}
}
