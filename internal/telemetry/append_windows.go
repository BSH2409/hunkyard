//go:build windows

package telemetry

import (
	"errors"
	"os"
	"time"
)

// appendLine guards the write with <file>.lock because O_APPEND writes are not
// atomic across processes on Windows.
func appendLine(path string, line []byte) error {
	lock := path + ".lock"
	deadline := time.Now().Add(time.Second)
	for {
		l, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			l.Close()
			break
		}
		if !errors.Is(err, os.ErrExist) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(2 * time.Millisecond)
	}
	defer os.Remove(lock)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(line)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}
