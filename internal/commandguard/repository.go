package commandguard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const gitTimeout = 3 * time.Second

type repository struct {
	dir     string
	options []string
}

// locationOptions keeps the options before a Git subcommand that choose the
// repository. -C is already in the folder.
func locationOptions(options []string) []string {
	var kept []string
	for i, option := range options {
		name, _, hasValue := strings.Cut(option, "=")
		if name != "--git-dir" && name != "--work-tree" {
			continue
		}
		kept = append(kept, option)
		if !hasValue && i+1 < len(options) {
			kept = append(kept, options[i+1])
		}
	}
	return kept
}

// read runs a Git command that changes nothing. Git's own refusal, as outside a
// repository or for a name it does not know, is empty output: the agent's command
// fails the same way.
func (r repository) read(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "git", slices.Concat([]string{"-C", r.dir}, r.options, []string{"-c", "core.fsmonitor=false"}, args)...)
	command.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	output, err := command.Output()
	var refusal *exec.ExitError
	if ctx.Err() == nil && errors.As(err, &refusal) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("git %s in %s: %w", args[0], r.dir, errors.Join(err, ctx.Err()))
	}
	return string(output), nil
}

func (r repository) count(args ...string) (int, error) {
	output, err := r.read(append([]string{"rev-list", "--count"}, args...)...)
	if err != nil || output == "" {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(output))
}

func (r repository) has(revision string) (bool, error) {
	output, err := r.read("rev-parse", "--verify", "--quiet", "--end-of-options", revision)
	return output != "", err
}

type changes struct{ staged, unstaged, untracked int }

// changes leaves deletions out: restoring a deleted file loses nothing.
func (r repository) changes(untracked string, paths ...string) (found changes, err error) {
	args := []string{"status", "--porcelain", "-z", "--no-renames", "--ignore-submodules=all", "--untracked-files=" + untracked, "--"}
	output, err := r.read(append(args, paths...)...)
	for entry := range strings.SplitSeq(output, "\x00") {
		if len(entry) < 2 {
			continue
		}
		index, workingTree := entry[0], entry[1]
		switch {
		case index == '?':
			found.untracked++
		case workingTree != ' ' && workingTree != 'D':
			found.unstaged++
		case index != ' ' && index != 'D':
			found.staged++
		}
	}
	return found, err
}

func (r repository) stashes() (int, error) {
	output, err := r.read("stash", "list", "--format=%H")
	return strings.Count(output, "\n"), err
}

// unpushedWork names the commits and stashes that no remote has.
func (r repository) unpushedWork() ([]string, error) {
	// The commits of a linked worktree, whose .git is a file, stay in its main repository.
	if info, _ := os.Stat(filepath.Join(r.dir, ".git")); info == nil || !info.IsDir() {
		return nil, nil
	}
	commits, err := r.count("HEAD", "--branches", "--not", "--remotes")
	if err != nil {
		return nil, err
	}
	stashes, err := r.stashes()
	if err != nil {
		return nil, err
	}
	var found []string
	if commits > 0 {
		found = append(found, counted(commits, "unpushed commit"))
	}
	if stashes > 0 {
		found = append(found, counted(stashes, "stash"))
	}
	return found, nil
}

func counted(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	if stem, endsInSh := strings.CutSuffix(noun, "sh"); endsInSh {
		return fmt.Sprintf("%d %sshes", count, stem)
	}
	return fmt.Sprintf("%d %ss", count, noun)
}
