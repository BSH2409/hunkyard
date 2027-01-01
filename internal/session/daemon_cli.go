package session

import (
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"time"

	"github.com/BSH2409/hunkyard/internal/browser"
	"github.com/BSH2409/hunkyard/internal/daemon"
)

var startDaemonForConnect = daemon.StartDaemon

func mustGetwd() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return cwd
}

func connectOrStartDaemon(key string, args []string, noOpen bool, openCmd string, quiet bool) (daemon.SessionEntry, bool, error) {
	entry, alive := daemon.FindAliveSession(key)
	if alive {
		if !quiet {
			fmt.Fprintf(os.Stderr, "Connected to hunkyard daemon at %s (session %s)\n", entry.BaseURL(), key)
		}
		if !noOpen && !daemon.DaemonHasBrowser(entry) {
			go browser.OpenBrowserWithCommand(entry.BaseURL(), openCmd)
		}
		return entry, false, nil
	}

	var err error
	entry, err = startDaemonForConnect(key, args)
	if err != nil {
		return daemon.SessionEntry{}, false, err
	}
	if !quiet {
		fmt.Fprintf(os.Stderr, "Started hunkyard daemon at %s (session %s, PID %d)\n", entry.BaseURL(), key, entry.PID)
		HintMissingIntegrations()
	}
	return entry, true, nil
}

func HintMissingIntegrations() {
	if os.Getenv("HUNKYARD_NO_INTEGRATION_CHECK") != "" {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	hintMissingIntegrationsFor(mustGetwd(), home)
}

func hintMissingIntegrationsFor(cwd, home string) {
	if InstalledAgentsFn != nil && len(InstalledAgentsFn(cwd, home)) > 0 {
		return
	}
	if CheckMissingIntegrationsFn == nil || PrintMissingHintsFn == nil {
		return
	}
	if missing := CheckMissingIntegrationsFn(cwd, home); len(missing) > 0 {
		PrintMissingHintsFn(missing)
	}
}

func installDaemonSignalHandler(pid int) {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, daemon.TerminationSignals()...)
	go func() {
		<-sigCh
		if proc, err := os.FindProcess(pid); err == nil {
			_ = daemon.TerminateProcess(proc)
		}
		os.Exit(0)
	}()
}

var (
	terminateDaemonProcess = daemon.TerminateProcess
	waitForDaemonExit      = daemon.WaitOrKill
	approvalSignalGrace    = 500 * time.Millisecond
)

func stopDaemonOnApproval(approved bool, entry daemon.SessionEntry, key string, cleanup bool) {
	if !approved {
		return
	}
	switch daemon.RequestShutdown(entry) {
	case daemon.ShutdownWrongDaemon:
		return
	case daemon.ShutdownUnavailable:
		file, err := daemon.ReadSessionFile(key)
		switch {
		case err != nil:
			// The daemon removed its session file, so it is already shutting
			// down for another client.
		case file.PID != entry.PID:
			// A newer daemon has the key; this one is not ours to signal or
			// clean up after.
			return
		default:
			// An older daemon without /api/shutdown gets the signal it always
			// got. On Windows that can be a hard kill, so its approved
			// /api/finish response gets a moment to reach the browser first.
			if runtime.GOOS == "windows" {
				time.Sleep(approvalSignalGrace)
			}
			if proc, err := os.FindProcess(entry.PID); err == nil {
				_ = terminateDaemonProcess(proc)
			}
		}
	}
	// A stopping daemon can still write the review, and a daemon started
	// meanwhile under the same key has loaded it, so the review (or, with
	// cleanup off, its pin screenshots) goes only once the daemon has exited
	// and nobody took the key over.
	if !waitForDaemonExit(entry.PID) {
		return
	}
	daemon.UnlessSessionTakenOver(key, entry.PID, func() {
		CleanupOnApproval(approved, entry.ReviewPath, cleanup)
	})
}

func dirArgs(paths []string) []string {
	var dirs []string
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			dirs = append(dirs, p)
		}
	}
	return dirs
}
