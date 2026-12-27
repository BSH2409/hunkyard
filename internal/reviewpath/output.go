package reviewpath

import (
	"path/filepath"
)

var absPath = filepath.Abs

func ReviewsDir(dataRoot string) (string, error) {
	abs, err := absPath(dataRoot)
	if err != nil {
		return "", err
	}
	return filepath.Join(abs, "reviews"), nil
}

// --output / config output means this data root (same role as ~/.hunkyard for
// reviews). Reusing the same root keeps keyed, per-branch behavior; it does
// not pin a single fixed review folder.
func Identity(dataRoot, key string) (string, error) {
	dir, err := ReviewsDir(dataRoot)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, key), nil
}
