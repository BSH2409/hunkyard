package reviewrequests

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

var gitHubAddress = "https://github.com/"

// checkout is a private copy of a pull request, without Git's own files.
type checkout struct {
	folder string
	diff   string
	files  []string
	shown  map[string]map[int]bool // the new lines that the diff shows, by file
	guides []guide
}

// guide is a file that tells how to work in the repository, as it was before the
// pull request, which must not change the rules it is reviewed by.
type guide struct {
	path, text string
	// isAlways guides are at the root or beside a changed file. The agent picks
	// from the others.
	isAlways bool
}

const (
	oneGuideLimit    = 60_000
	linkedGuideCount = 150
	checkoutTimeout  = 20 * time.Minute
)

var (
	objectID         = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
	gitLoginFailure  = regexp.MustCompile(`(?i)authentication failed|could not read username|invalid username or token`)
	rootGuides       = []string{".github/copilot-instructions.md", ".github/CONTRIBUTING.md", "docs/CONTRIBUTING.md", ".cursorrules", "STYLEGUIDE.md", "STYLE_GUIDE.md", "CODE_REVIEW.md"}
	folderGuides     = []string{"AGENTS.md", "CLAUDE.md", "CONTRIBUTING.md", "REVIEW.md"}
	selectableGuides = regexp.MustCompile(`^\.(?:agents|claude)/skills/[^/]+/SKILL\.md$|^\.claude/rules/.+\.md$|^\.github/instructions/.+\.md$|^\.cursor/rules/.+\.mdc?$`)
	guideLink        = regexp.MustCompile(`[\w.-]+(?:/[\w.-]+)*\.mdc?\b`)
)

// gitCopy runs Git on a private clone. The user's own Git settings stay out, so
// that none of their filters, hooks and address rewrites apply.
type gitCopy struct{ clone, token string }

func (g gitCopy) run(ctx context.Context, args ...string) ([]byte, error) {
	args = append([]string{
		"--git-dir=" + g.clone, "-c", "core.hooksPath=" + os.DevNull, "-c", "core.symlinks=false", "-c", "core.quotePath=false",
		"-c", "credential.helper=", "-c", "credential.helper=!gh auth git-credential",
	}, args...)
	command := exec.CommandContext(ctx, "git", args...)
	command.Env = append(os.Environ(), "GH_TOKEN="+g.token, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err == nil {
		return output, nil
	}
	reason := strings.TrimSpace(stderr.String())
	switch {
	case offlineFailure.MatchString(reason):
		return nil, fmt.Errorf("%w: %s", errOffline, reason)
	case gitLoginFailure.MatchString(reason):
		return nil, fmt.Errorf("%w: %s", errSignedOut, reason)
	}
	return nil, fmt.Errorf("git: %w: %s", err, reason)
}

func clonePath(home, repository string) string {
	return filepath.Join(folderIn(home), "clones", strings.ReplaceAll(repository, "/", "__")+".git")
}

func (a account) checkOut(ctx context.Context, home, repository string, pull pullRequest) (copied checkout, err error) {
	ctx, cancel := context.WithTimeout(ctx, checkoutTimeout)
	defer cancel()
	if !repositoryName.MatchString(repository) || !objectID.MatchString(pull.MergeBase) || !objectID.MatchString(pull.Head) {
		return checkout{}, fmt.Errorf("%s has no commits to compare", repository)
	}
	git := gitCopy{clonePath(home, repository), a.token}
	if err := os.MkdirAll(git.clone, 0o700); err != nil {
		return checkout{}, err
	}
	if _, err := git.run(ctx, "init", "-q", "--bare"); err != nil {
		return checkout{}, err
	}
	if _, err := git.run(ctx, "fetch", "-q", "--no-tags", "--no-write-fetch-head", "--depth=1", gitHubAddress+repository+".git", pull.MergeBase, pull.Head); err != nil {
		return checkout{}, err
	}
	// The next review then fetches only what is new since this commit.
	if _, err := git.run(ctx, "update-ref", "refs/heads/base", pull.MergeBase); err != nil {
		return checkout{}, err
	}
	now := time.Now()
	_ = os.Chtimes(git.clone, now, now)

	checkouts := filepath.Join(folderIn(home), "checkouts")
	if err := os.MkdirAll(checkouts, 0o700); err != nil {
		return checkout{}, err
	}
	if copied.folder, err = os.MkdirTemp(checkouts, "pull-"); err != nil {
		return checkout{}, err
	}
	defer func() {
		if err != nil {
			copied.remove()
		}
	}()
	if _, err := git.run(ctx, "--work-tree="+copied.folder, "read-tree", "--reset", "-u", pull.Head); err != nil {
		return copied, err
	}
	diff, err := git.run(ctx, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--find-renames", pull.MergeBase, pull.Head)
	if err != nil {
		return copied, err
	}
	names, err := git.run(ctx, "diff", "--name-only", "-z", "--find-renames", pull.MergeBase, pull.Head)
	if err != nil {
		return copied, err
	}
	copied.diff = string(diff)
	copied.files = strings.FieldsFunc(string(names), func(r rune) bool { return r == 0 })
	if copied.shown, err = shownLines(copied.diff, copied.files); err != nil {
		return copied, err
	}
	copied.guides, err = git.guides(ctx, pull.MergeBase, copied.files)
	return copied, err
}

func (c checkout) remove() { _ = os.RemoveAll(c.folder) }

// shownLines relies on Git naming the files in the same order as it shows them.
func shownLines(diff string, files []string) (map[string]map[int]bool, error) {
	parts := strings.Split("\n"+diff, "\ndiff --git ")[1:]
	if len(parts) != len(files) {
		return nil, fmt.Errorf("the diff has %d files and not %d", len(parts), len(files))
	}
	shown := map[string]map[int]bool{}
	for i, file := range files {
		shown[file] = map[int]bool{}
		for _, hunk := range vcs.ParseUnifiedDiff(parts[i]) {
			for _, line := range hunk.Lines {
				if line.NewNum > 0 {
					shown[file][line.NewNum] = true
				}
			}
		}
	}
	return shown, nil
}

func (g gitCopy) guides(ctx context.Context, commit string, files []string) ([]guide, error) {
	tree, err := g.run(ctx, "ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, err
	}
	near := foldersAbove(files)
	var guides []guide
	unread := map[string]bool{}
	take := func(name string, isAlways bool) error {
		text, err := g.run(ctx, "cat-file", "blob", commit+":"+name)
		delete(unread, name)
		guides = append(guides, guide{path: name, text: shortened(string(text), oneGuideLimit), isAlways: isAlways})
		return err
	}
	for entry := range strings.SplitSeq(string(tree), "\x00") {
		details, name, _ := strings.Cut(entry, "\t")
		// A link has mode 120000.
		if !strings.HasPrefix(details, "100") {
			continue
		}
		unread[name] = true
		isAlways := slices.Contains(rootGuides, name) || slices.Contains(folderGuides, path.Base(name)) && near[path.Dir(name)]
		if isAlways || slices.Contains(folderGuides, path.Base(name)) || selectableGuides.MatchString(name) {
			if err := take(name, isAlways); err != nil {
				return nil, err
			}
		}
	}
	// Guidance is often split up, so that one file only names the others. The loop
	// also reaches the guides that it adds itself.
	limit := len(guides) + linkedGuideCount
	for at := 0; at < len(guides); at++ {
		for _, name := range guides[at].links() {
			if !unread[name] || len(guides) == limit {
				continue
			}
			if err := take(name, false); err != nil {
				return nil, err
			}
		}
	}
	return guides, nil
}

func foldersAbove(files []string) map[string]bool {
	above := map[string]bool{".": true}
	for _, file := range files {
		for folder := path.Dir(file); !above[folder]; folder = path.Dir(folder) {
			above[folder] = true
		}
	}
	return above
}

// links are the Markdown files that the guide names, from the root or from its own folder.
func (g guide) links() []string {
	var names []string
	for _, link := range guideLink.FindAllString(g.text, -1) {
		names = append(names, path.Clean(link), path.Join(path.Dir(g.path), link))
	}
	return names
}
