//go:build !windows

package daemon

import (
	"errors"
	"os"
	"syscall"
)

// Includes SIGHUP so terminal hang-up cleans up the daemon.
func ShutdownSignals() []os.Signal {
	return []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP}
}

// SIGHUP is intentionally excluded here; users hitting Ctrl+C or sending TERM
// should propagate, but the CLI should not propagate its own SIGHUP if its tty
// disconnects.
func terminationSignals() []os.Signal {
	return []os.Signal{syscall.SIGINT, syscall.SIGTERM}
}

func terminateProcess(proc *os.Process) error {
	return proc.Signal(syscall.SIGTERM)
}

func processExists(proc *os.Process) bool {
	return signalProbeAlive(proc.Signal(syscall.Signal(0)))
}

// kill(2) reports EPERM for a PID that exists but may not be signalled, so
// EPERM still counts as alive. Sandboxes such as pi-sandbox deny signalling the
// daemon child; treating that as dead starts a duplicate daemon on every review
// round.
func signalProbeAlive(err error) bool {
	return err == nil || errors.Is(err, syscall.EPERM)
}
