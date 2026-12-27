//go:build !windows

package atomicfile

import "os"

func rename(from, to string) error { return os.Rename(from, to) }

// ReadFile reads a file that another process may be replacing.
func ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }
