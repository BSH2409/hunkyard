package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
)

// AtomicWriteFile replaces target, creating its folder when it is missing.
func AtomicWriteFile(target string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return fmt.Errorf("creating directory %s: %w", filepath.Dir(target), err)
	}
	return atomicfile.Replace(target, data, perm)
}
