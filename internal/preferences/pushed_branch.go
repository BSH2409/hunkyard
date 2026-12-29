package preferences

import (
	"cmp"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/shellscript"
)

var pushedRange = regexp.MustCompile(`(?m)^\s*\+?\s*([0-9a-f]{7,40})\.{2,3}([0-9a-f]{7,40})\s+\S+ -> `)

type pushedBranch struct {
	Folder string `json:"folder"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
	Commit string `json:"commit"`
	Range  string `json:"range"`
}

func lastPush(command, cwd, output string) (pushedBranch, bool) {
	var last pushedBranch
	for _, run := range shellscript.Read(command) {
		dir, args := run.Dir, []string(nil)
		if gitDir, git, isGit := shellscript.GitSubcommand(run.Words, run.Dir); isGit {
			if git[0] != "push" || slices.Contains(git, "--dry-run") || slices.Contains(git, "-n") {
				continue
			}
			dir, args = gitDir, git[1:]
		} else if path.Base(run.Words[0]) != "gh" || len(run.Words) < 3 || run.Words[1] != "pr" || run.Words[2] != "create" {
			continue
		}
		folder := shellscript.Resolve(cwd, dir)
		if _, err := os.Stat(folder); err != nil {
			folder = cwd
		}
		branch, commit := pushedCommit(args, folder)
		if commit == "" {
			continue
		}
		defaultBranch, base := pushBase(commit, folder, output)
		if base == "" {
			continue
		}
		last = pushedBranch{Folder: folder, Branch: branch, Base: base, Commit: commit, Range: defaultBranch + "..." + branch}
		if defaultBranch == "" || branch == "HEAD" {
			last.Range = shortCommit(base) + ".." + shortCommit(commit)
		}
	}
	return last, last.Commit != ""
}

func shortCommit(commit string) string { return commit[:min(len(commit), 10)] }

func pushedCommit(args []string, dir string) (branch, commit string) {
	var positional []string
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--delete" || arg == "-d" || arg == "--tags":
			return "", ""
		case arg == "-o" || arg == "--push-option":
			i++
		case !strings.HasPrefix(arg, "-"):
			positional = append(positional, arg)
		}
	}
	source := "HEAD"
	if len(positional) > 1 {
		source, _, _ = strings.Cut(strings.TrimPrefix(positional[1], "+"), ":")
	}
	if source == "" || strings.HasPrefix(source, "refs/tags/") || gitOutput(dir, "rev-parse", "--verify", "--quiet", "refs/tags/"+source) != "" {
		return "", ""
	}
	commit = gitOutput(dir, "rev-parse", "--verify", "--quiet", source+"^{commit}")
	if commit == "" {
		source, commit = "HEAD", gitOutput(dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	}
	branch = strings.TrimSpace(gitOutput(dir, "rev-parse", "--abbrev-ref", source))
	return cmp.Or(branch, source), strings.TrimSpace(commit)
}

// A push to the default branch has moved it to commit already: its base is
// then the commit that output says the remote was at before.
func pushBase(commit, dir, output string) (defaultBranch, base string) {
	for _, branch := range []string{"origin/HEAD", "origin/main", "origin/master"} {
		if base = strings.TrimSpace(gitOutput(dir, "merge-base", commit, branch)); base != "" {
			defaultBranch = strings.TrimSpace(gitOutput(dir, "rev-parse", "--abbrev-ref", branch))
			break
		}
	}
	if base != commit {
		return defaultBranch, base
	}
	for _, match := range pushedRange.FindAllStringSubmatch(output, -1) {
		if strings.HasPrefix(commit, match[2]) {
			return "", match[1]
		}
	}
	return "", ""
}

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
