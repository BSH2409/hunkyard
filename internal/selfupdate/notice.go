package selfupdate

import (
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"golang.org/x/term"
)

// Commands a person runs at a terminal. Agent-facing commands, hooks and the
// daemon never show the notice.
var noticeCommands = []string{"review", "status", "inbox", "stats", "resume", "cleanup", "config", "check", "stop", "yard", "doctor", "tools", "preferences yard", "--version"}

func IsNoticeCommand(command string) bool { return slices.Contains(noticeCommands, command) }

func canShowNotice(command string, args []string, getenv func(string) string, isTerminal bool, installSource string, configOff bool) bool {
	return isTerminal &&
		getenv("CI") == "" &&
		!updateChecksOff(getenv, configOff) &&
		installSource == buildinfo.SourceRelease &&
		IsNoticeCommand(command) &&
		!slices.Contains(args, "--json")
}

func ShowUpdateNotice(command string, args []string, stderr io.Writer) {
	terminal := term.IsTerminal(int(os.Stdout.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
	if !IsNoticeCommand(command) || !terminal {
		return
	}
	if !canShowNotice(command, args, os.Getenv, terminal, buildinfo.InstallSource(), configChecksOff()) {
		return
	}
	if noticeFromCache(time.Now(), stderr) {
		_ = startOwnCommand("_update-check")
	}
}

// A due refresh is recorded first, so a check that fails is not retried on
// every run.
func noticeFromCache(now time.Time, stderr io.Writer) bool {
	cached, ok := ReadUpdateCheck()
	if ok && IsNewerVersion(cached.Latest, buildinfo.Version) {
		fmt.Fprintf(stderr, "Hunkyard %s is available (you have %s). Run \"hunkyard update\".\n", cached.Latest, buildinfo.Version)
	}
	return claimDueCheck(now, cached)
}
