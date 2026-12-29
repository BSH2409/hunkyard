package undo

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"syscall"
)

// workingTree looks at files the way Git does: nothing exists beyond a symlink.
type workingTree struct {
	lstat   func(name string) (os.FileInfo, error)
	folders map[string]bool
}

func workingTreeAt(root string) workingTree {
	return workingTree{
		lstat:   func(name string) (os.FileInfo, error) { return os.Lstat(filepath.Join(root, filepath.FromSlash(name))) },
		folders: map[string]bool{},
	}
}

func workingTreeIn(root *os.Root) workingTree {
	return workingTree{lstat: root.Lstat, folders: map[string]bool{}}
}

// at returns nil for a file that is absent. obstacle is the file or symlink that is in
// the place of one of its folders.
func (w workingTree) at(name string) (info os.FileInfo, obstacle string, err error) {
	if parent := path.Dir(name); parent != "." && !w.folders[parent] {
		above, obstacle, err := w.at(parent)
		if err != nil || above == nil {
			return nil, obstacle, err
		}
		if !above.IsDir() {
			return nil, parent, nil
		}
		w.folders[parent] = true
	}
	info, err = w.lstat(name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, "", nil
	}
	return info, "", err
}
