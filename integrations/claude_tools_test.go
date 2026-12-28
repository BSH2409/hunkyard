package integrationassets

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeClaudeTools(t *testing.T) string {
	t.Helper()
	files, err := ClaudeTools()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, data := range files {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(name)), data)
	}
	return dir
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeToolsHoldTheYardUnderTheirOwnName(t *testing.T) {
	files, err := ClaudeTools()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".claude-plugin/plugin.json", "hooks/hooks.json", "hooks/register.tsx", "yard/hooks/register.tsx", "yard/hooks/client.tsx", "yard/types/index.d.ts"} {
		if len(files[name]) == 0 {
			t.Errorf("%s is missing", name)
		}
	}
	for name, data := range files {
		if strings.Contains(string(data), "hunkyard-yard") {
			t.Errorf("%s still uses the separate plugin's name, whose state this plugin may not write", name)
		}
	}
}

func addModTests(t *testing.T, from, to string) {
	t.Helper()
	err := fs.WalkDir(os.DirFS(from), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(filepath.Join(from, name))
		writeFile(t, filepath.Join(to, name), []byte(strings.ReplaceAll(string(data), "hunkyard-yard", "hunkyard-tools")))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestClaudeToolsModTests(t *testing.T) {
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude is not on PATH")
	}
	run := func(t *testing.T, verb, dir string) {
		t.Helper()
		if output, err := exec.Command("claude", "plugin", verb, dir).CombinedOutput(); err != nil {
			t.Errorf("claude plugin %s: %v\n%s", verb, err, output)
		}
	}
	t.Run("tools", func(t *testing.T) {
		t.Parallel()
		dir := writeClaudeTools(t)
		addModTests(t, "claude-code-tools/tests", filepath.Join(dir, "tests"))
		run(t, "validate", dir)
		run(t, "test", dir)
	})
	t.Run("the Yard under the plugin's name", func(t *testing.T) {
		t.Parallel()
		dir := writeClaudeTools(t)
		addModTests(t, "claude-code-yard/tests", filepath.Join(dir, "yard", "tests"))
		writeFile(t, filepath.Join(dir, "hooks", "register.tsx"), []byte("import type { Register } from 'claude-code'\nimport { register as yard } from '../yard/hooks/register'\nexport const register: Register = (on, options) => { yard(on, options) }\n"))
		run(t, "test", dir)
	})
}
