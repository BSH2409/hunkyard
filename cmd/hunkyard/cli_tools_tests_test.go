//go:build !windows

package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func TestToolsTestsSetsShowsAndClearsTheCommand(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	testutil.Git(t, repo, "init", "-q")
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := toolsTests(&out, home, repo, args)
		return strings.TrimSpace(out.String()), err
	}
	if _, err := run("go test ./... --short"); err != nil {
		t.Fatal(err)
	}
	if shown, err := run(); err != nil || shown != "go test ./... --short" {
		t.Errorf("shown = %q, %v", shown, err)
	}
	for _, args := range [][]string{{"go", "test"}, {"--json"}, {" "}, {"--clear", "x"}} {
		var usage clicmd.ExitError
		if _, err := run(args...); !errors.As(err, &usage) || usage.Code != 2 || usage.Error() != toolsTestsUsage {
			t.Errorf("%q: %v", args, err)
		}
	}
	if _, err := run("--clear"); err != nil {
		t.Fatal(err)
	}
	if shown, _ := run(); shown != "No test command for this repository" {
		t.Errorf("after --clear: %q", shown)
	}
	if err := toolsTests(&bytes.Buffer{}, home, t.TempDir(), []string{"make test"}); err == nil || !strings.Contains(err.Error(), "not in a Git repository") {
		t.Errorf("outside a repository: %v", err)
	}
}

func TestSwitchingTestsOnSaysHowToSetACommand(t *testing.T) {
	home, repo := claudeHome(t), t.TempDir()
	testutil.Git(t, repo, "init", "-q")
	t.Chdir(repo)
	writeClaudeProfile(t, home, ".claude", nil, true)
	report := func() string {
		var out bytes.Buffer
		if !reportTools(&out, &bytes.Buffer{}, toolsSetup{home}, nil, false) {
			t.Fatal("no report")
		}
		return out.String()
	}
	if strings.Contains(report(), "tools tests") {
		t.Error("said while the tool is off")
	}
	if err := switchClaudeTool(home, tools.TurnTests, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report(), "hunkyard tools tests 'COMMAND'") {
		t.Errorf("no hint in\n%s", report())
	}
	if err := toolsTests(&bytes.Buffer{}, home, repo, []string{"make test"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(report(), "tools tests") {
		t.Error("said although a command is set")
	}
}
