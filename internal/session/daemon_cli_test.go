package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDirArgs(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "subdir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(tmp, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name  string
		paths []string
		want  int
	}{
		{"empty", nil, 0},
		{"files only", []string{file}, 0},
		{"dirs only", []string{dir}, 1},
		{"mixed", []string{file, dir}, 1},
		{"nonexistent", []string{"/no/such/path"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := dirArgs(tt.paths)
			if len(got) != tt.want {
				t.Errorf("dirArgs(%v) returned %d dirs, want %d", tt.paths, len(got), tt.want)
			}
		})
	}
}

func stubIntegrationHooks(t *testing.T, installed map[string]bool, missing []string) *[]string {
	t.Helper()
	oldInstalled, oldCheck, oldPrint := InstalledAgentsFn, CheckMissingIntegrationsFn, PrintMissingHintsFn
	t.Cleanup(func() {
		InstalledAgentsFn, CheckMissingIntegrationsFn, PrintMissingHintsFn = oldInstalled, oldCheck, oldPrint
	})
	var printed []string
	InstalledAgentsFn = func(string, string) map[string]bool { return installed }
	CheckMissingIntegrationsFn = func(string, string) []string { return missing }
	PrintMissingHintsFn = func(m []string) int { printed = m; return len(m) }
	return &printed
}

func TestHintMissingIntegrations(t *testing.T) {
	t.Run("prints missing integrations", func(t *testing.T) {
		t.Setenv("HUNKYARD_NO_INTEGRATION_CHECK", "")
		printed := stubIntegrationHooks(t, nil, []string{"codex"})
		HintMissingIntegrations()
		if len(*printed) != 1 || (*printed)[0] != "codex" {
			t.Errorf("printed = %v, want [codex]", *printed)
		}
	})
	t.Run("silent when an integration is installed", func(t *testing.T) {
		t.Setenv("HUNKYARD_NO_INTEGRATION_CHECK", "")
		printed := stubIntegrationHooks(t, map[string]bool{"claude-code": true}, []string{"codex"})
		HintMissingIntegrations()
		if *printed != nil {
			t.Errorf("printed = %v, want nothing", *printed)
		}
	})
	t.Run("disabled by HUNKYARD_NO_INTEGRATION_CHECK", func(t *testing.T) {
		t.Setenv("HUNKYARD_NO_INTEGRATION_CHECK", "1")
		printed := stubIntegrationHooks(t, nil, []string{"codex"})
		HintMissingIntegrations()
		if *printed != nil {
			t.Errorf("printed = %v, want nothing", *printed)
		}
	})
}
