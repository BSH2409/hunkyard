package commandguard

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/shellscript"
)

// Agents make and delete repositories here all the time.
var temporaryFolders = []string{os.TempDir(), "/tmp"}

func removalLoss(home, cwd, dir string, words []string) (string, error) {
	read := shellscript.ReadArguments(words)
	if !read.Has("rR", "--recursive") {
		return "", nil
	}
	cwd, home = realFolder(cwd), realFolder(home)
	for _, name := range slices.Concat(read.Operands, read.Paths) {
		for _, target := range removalTargets(dir, name) {
			switch {
			case target.folder == filepath.Dir(target.folder):
				return "deletes every file on this computer", nil
			case contains(target.folder, home):
				return "deletes your home folder", nil
			}
			loss, err := repositoryLoss(target, cwd)
			if loss != "" || err != nil {
				return loss, err
			}
		}
	}
	return "", nil
}

type removalTarget struct {
	folder string
	// isContents is a removal of FOLDER/*, which leaves .git and other hidden files.
	isContents bool
}

// removalTargets has the folders a word names. rm removes a link, not what it
// points to.
func removalTargets(dir, name string) []removalTarget {
	if strings.Contains(name, shellscript.Unresolved) {
		return nil
	}
	name = shellscript.Resolve(dir, name)
	if filepath.Base(name) == "*" {
		return []removalTarget{{folder: realFolder(filepath.Dir(name)), isContents: true}}
	}
	matches := []string{name}
	if strings.ContainsAny(name, "*?[") {
		matches, _ = filepath.Glob(name)
	}
	var targets []removalTarget
	for _, match := range matches {
		if info, err := os.Lstat(match); err == nil && info.IsDir() {
			targets = append(targets, removalTarget{folder: realFolder(match)})
		}
	}
	return targets
}

func repositoryLoss(target removalTarget, cwd string) (string, error) {
	root := repositoryTakenBy(target.folder, cwd)
	isTemporary := func(folder string) bool { return contains(realFolder(folder), root) }
	if root == "" || !contains(root, cwd) && slices.ContainsFunc(temporaryFolders, isTemporary) {
		return "", nil
	}
	var losses []string
	repo := repository{dir: root}
	if filepath.Base(target.folder) != ".git" {
		found, err := repo.changes("all")
		if err != nil {
			return "", err
		}
		if files := found.staged + found.unstaged + found.untracked; files > 0 {
			losses = append(losses, "uncommitted changes in "+counted(files, "file"))
		}
	}
	if !target.isContents || target.folder != root {
		onlyHere, err := repo.unpushedWork()
		if err != nil {
			return "", err
		}
		losses = append(losses, onlyHere...)
	}
	if len(losses) == 0 {
		return "", nil
	}
	return fmt.Sprintf("deletes the repository %s with %s", filepath.Base(root), strings.Join(losses, " and ")), nil
}

// repositoryTakenBy is the repository whose folder or .git folder is removed, or
// the one the agent works in when a folder above it is.
func repositoryTakenBy(folder, cwd string) string {
	root := folder
	if filepath.Base(root) == ".git" {
		root = filepath.Dir(root)
	}
	if isRepository(root) {
		return root
	}
	for root = cwd; !isRepository(root); root = filepath.Dir(root) {
		if root == filepath.Dir(root) {
			return ""
		}
	}
	if contains(folder, root) {
		return root
	}
	return ""
}

func isRepository(folder string) bool {
	_, err := os.Lstat(filepath.Join(folder, ".git"))
	return err == nil
}

func contains(folder, name string) bool {
	relative, err := filepath.Rel(folder, name)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func realFolder(folder string) string {
	if resolved, err := filepath.EvalSymlinks(folder); err == nil {
		return resolved
	}
	return filepath.Clean(folder)
}
