//go:build windows

package daemon

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// The Win32 SDK names this STILL_ACTIVE; golang.org/x/sys/windows does not
// export it, so we mirror the constant here.
const stillActive uint32 = 259

// Windows only delivers os.Interrupt and os.Kill via signal.Notify;
// SIGHUP/SIGTERM do not exist as deliverable signals on Windows.
func ShutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}

func terminationSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}

// We first try GenerateConsoleCtrlEvent(CTRL_BREAK_EVENT, pid) so the daemon's
// signal.NotifyContext handler runs (the daemon child is spawned with
// CREATE_NEW_PROCESS_GROUP, so the event targets only that group).
func terminateProcess(proc *os.Process) error {
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(proc.Pid)); err == nil {
		return nil
	}
	return proc.Kill()
}

// On Windows os.FindProcess returns a handle that may outlive the process, so we
// open the process explicitly and inspect its exit code.
func processExists(proc *os.Process) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(proc.Pid))
	if err != nil {
		return openProcessProbeAlive(err)
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return openProcessProbeAlive(err)
	}
	// If the process happens to exit with code STILL_ACTIVE (259) this
	// reports a false positive, but that's extremely unlikely for hunkyard.
	return code == stillActive
}

// ERROR_ACCESS_DENIED tells us our own token is too restricted to query the
// process, not that the process is gone. Treating it as dead would make hunkyard
// believe its own live daemon died and spawn a duplicate on every review round.
// The /api/health probe in isDaemonAlive is the real authority for liveness.
func openProcessProbeAlive(err error) bool {
	if err == nil {
		return true
	}
	return errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
