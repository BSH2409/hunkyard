package preferences

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"

	"github.com/BSH2409/hunkyard/internal/shellscript"
)

func workingTreeRoot(dir string) string {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// Outside Git it is the folder itself.
func repositoryRoot(cwd string) string {
	folder := realFolder(cwd)
	return cmp.Or(workingTreeRoot(folder), folder)
}

// Git finds a repository from the real folder. An edit may be about to create
// the last part of it.
func realFolder(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	parent := filepath.Dir(dir)
	if parent == dir {
		return dir
	}
	return filepath.Join(realFolder(parent), filepath.Base(dir))
}

func sharedGitDir(root string) string {
	dir := filepath.Join(root, ".git")
	if pointer, err := os.ReadFile(dir); err == nil {
		dir = shellscript.Resolve(root, strings.TrimSpace(strings.TrimPrefix(string(pointer), "gitdir:")))
	}
	if shared, err := os.ReadFile(filepath.Join(dir, "commondir")); err == nil {
		dir = shellscript.Resolve(dir, strings.TrimSpace(string(shared)))
	}
	return dir
}
