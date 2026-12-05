//go:build windows

package telemetry

import (
	"os"

	"golang.org/x/sys/windows"
)

// appendLine takes an OS lock on the data file because O_APPEND writes are not
// atomic across processes on Windows. A crash releases the lock, and a busy
// lock fails at once rather than waiting.
func appendLine(path string, line []byte) error {
	// O_RDWR: with O_WRONLY|O_APPEND Go grants only FILE_APPEND_DATA, and
	// LockFileEx needs read or write access on the handle.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	h := windows.Handle(f.Fd())
	var ol windows.Overlapped
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
	// The lock is on a byte range past any real offset, so it never blocks the write.
	ol.Offset, ol.OffsetHigh = 0xFFFFFFFF, 0x7FFFFFFF
	if err := windows.LockFileEx(h, flags, 0, 1, 0, &ol); err != nil {
		f.Close()
		return err
	}
	_, werr := f.Write(line)
	windows.UnlockFileEx(h, 0, 1, 0, &ol)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}
