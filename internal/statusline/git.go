package statusline

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type GitFigures struct {
	Branch                            string
	Ahead, Behind                     int
	Staged, Changed, New, Conflicting int
}

func (g GitFigures) changes() string {
	return strings.TrimSpace(counted("✓", g.Staged, "~", g.Changed) + " " + counted("?", g.New, "!", g.Conflicting))
}

func readGit(ctx context.Context, dir string) (GitFigures, error) {
	command := exec.CommandContext(ctx, "git", "-C", dir, "-c", "core.fsmonitor=false", "--no-optional-locks", "status", "--porcelain=v2", "--branch", "--untracked-files=normal")
	command.Env = append(os.Environ(), "LC_ALL=C")
	output, err := command.Output()
	if err != nil {
		return GitFigures{}, err
	}
	return parseGitStatus(string(output)), nil
}

func parseGitStatus(output string) GitFigures {
	var git GitFigures
	commit := ""
	for line := range strings.Lines(output) {
		kind, rest, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		switch kind {
		case "#":
			name, value, _ := strings.Cut(rest, " ")
			switch name {
			case "branch.oid":
				commit = value
			case "branch.head":
				git.Branch = value
			case "branch.ab":
				_, _ = fmt.Sscanf(value, "+%d -%d", &git.Ahead, &git.Behind)
			}
		case "1", "2":
			// The state in the index, then in the working tree.
			if rest[0] != '.' {
				git.Staged++
			}
			if rest[1] != '.' {
				git.Changed++
			}
		case "u":
			git.Conflicting++
		case "?":
			git.New++
		}
	}
	if git.Branch == "(detached)" {
		git.Branch = "@" + commit[:min(len(commit), 7)]
	}
	return git
}
