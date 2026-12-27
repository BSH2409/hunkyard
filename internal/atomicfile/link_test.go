package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinkTarget(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"direct": "file", "chain": "direct", "missing": "absent", "cycle": "cycle-back", "cycle-back": "cycle",
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skipf("needs symlinks: %v", err)
		}
	}
	for name, want := range map[string]string{
		"file": "file", "direct": "file", "chain": "file", "missing": "absent", "never-written": "never-written",
	} {
		got, err := LinkTarget(filepath.Join(dir, name))
		if err != nil || got != filepath.Join(dir, want) {
			t.Errorf("LinkTarget(%s) = %s, %v; want %s", name, got, err, want)
		}
	}
	if got, err := LinkTarget(filepath.Join(dir, "cycle")); err == nil {
		t.Errorf("LinkTarget(cycle) = %s, want an error", got)
	}
}
