// Package atomicfile holds what writers that replace a file by renaming over
// it have in common.
package atomicfile

import (
	"fmt"
	"os"
	"path/filepath"
)

// LinkTarget follows the symlinks at path and returns the file to replace, so
// the link itself survives. The file need not exist.
func LinkTarget(path string) (string, error) {
	current, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	seen := map[string]bool{}
	for {
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			return current, nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return current, nil
		}
		if seen[current] {
			return "", fmt.Errorf("symlink cycle at %s", current)
		}
		seen[current] = true
		target, err := os.Readlink(current)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(current), target)
		}
		current = filepath.Clean(target)
	}
}
