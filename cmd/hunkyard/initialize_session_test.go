package main

import (
	"bytes"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/server"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestInitializeSessionTimeoutNamesTheStep(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stalled git is a POSIX shell wrapper")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	for _, tc := range []struct {
		name, stalled     string
		ranged            bool
		wantStep, wantLog string
	}{
		{name: "working tree", stalled: "status", wantStep: "while reading the changes", wantLog: "vcs.gitStatusSnapshotInDir"},
		{name: "range", stalled: "--name-status", ranged: true, wantStep: "while reading the commit range", wantLog: "vcs.ChangedFilesBetweenSHAs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := testutil.InitTestRepo(t)
			resetDefaultBranchOnce()
			t.Chdir(dir)
			base := testutil.Git(t, dir, "rev-parse", "HEAD")
			testutil.Git(t, dir, "checkout", "-b", "feature")
			testutil.WriteFile(t, dir+"/README.md", "# Modified\n")
			testutil.Git(t, dir, "commit", "-am", "change")
			sc := &server.DaemonCLIConfig{}
			if tc.ranged {
				sc.Focus = &session.Focus{Kind: session.FocusRange, BaseSHA: base, HeadSHA: testutil.Git(t, dir, "rev-parse", "HEAD")}
			}
			bin := t.TempDir()
			wrapper := "#!/bin/sh\ncase \" $* \" in *\" " + tc.stalled + "\"*) exec sleep 5;; esac\nexec '" + git + "' \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			var logged bytes.Buffer
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })

			_, err := initializeSession(sc, 2*time.Second)
			if err == nil || !strings.Contains(err.Error(), "timed out after 2s "+tc.wantStep) {
				t.Fatalf("error = %v, want the step %q", err, tc.wantStep)
			}
			if !strings.Contains(logged.String(), tc.wantLog) {
				t.Fatalf("the log does not show %s:\n%s", tc.wantLog, logged.String())
			}
		})
	}
}

func TestInitializeSessionRefusesARangeItCannotShow(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	resetDefaultBranchOnce()
	t.Chdir(dir)
	testutil.WriteFile(t, dir+"/README.md", "# Modified\n")
	missing := strings.Repeat("1", 40)
	_, err := initializeSession(&server.DaemonCLIConfig{Focus: &session.Focus{Kind: session.FocusRange, BaseSHA: missing, HeadSHA: missing}}, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "cannot show the requested range") {
		t.Fatalf("error = %v, want the range refused", err)
	}
}
