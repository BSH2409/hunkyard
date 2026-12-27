//go:build !windows

package session

import "os"

func renameAtomic(src, dst string) error {
	return os.Rename(src, dst)
}

func ReadFileShared(path string) ([]byte, error) {
	return os.ReadFile(path)
}
