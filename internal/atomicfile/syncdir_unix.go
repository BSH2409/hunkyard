//go:build !windows

package atomicfile

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// SyncDir makes renames in dir durable where the filesystem can: some answer
// EINVAL or EISDIR to a folder sync.
func SyncDir(dir string) error {
	folder, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer folder.Close()
	if err := folder.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.EISDIR) {
		return fmt.Errorf("sync directory: %w", err)
	}
	return nil
}
