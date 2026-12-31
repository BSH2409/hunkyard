package preferences

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/shellscript"
)

func gitPaths(dir string, input []string, args ...string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	command.Stdin = strings.NewReader(strings.Join(input, "\x00"))
	out, err := command.Output()
	if err != nil {
		return nil
	}
	var paths []string
	for name := range bytes.SplitSeq(out, []byte{0}) {
		if len(name) > 0 {
			paths = append(paths, string(name))
		}
	}
	return paths
}

// A deletion leaves nothing of the file in the commit, so it is not listed.
func changedPaths(dir string, args ...string) []string {
	return gitPaths(dir, nil, append([]string{"diff", "-z", "--name-only", "--diff-filter=d"}, args...)...)
}

func untrackedPaths(dir string, args ...string) []string {
	return gitPaths(dir, nil, append([]string{"ls-files", "-z", "--full-name", "--others"}, args...)...)
}

// The guard judges a command before it runs. What the command stages, unstages
// and writes before its commit is applied here to the index and files as they
// are now.
func pathsToCommit(action gitAction, command, shellDir, dir string) []string {
	paths := changedPaths(dir, "--cached")
	written := writtenFiles{root: repositoryRoot(dir)}
	for _, run := range shellscript.Read(command)[:action.Position] {
		runDir := shellscript.Resolve(shellDir, run.Dir)
		written.add(filesWrittenBy(run, runDir))
		segmentDir, rest, ok := shellscript.GitSubcommand(run.Words, runDir)
		if !ok {
			continue
		}
		if rest[0] == "mv" {
			moved := writtenFiles{root: written.root}
			moved.add(copyDestinations(rest[1:], segmentDir))
			paths = append(paths, moved.names...)
		}
		paths = append(paths, pathsAdded(readAddCommand(rest), segmentDir, written)...)
		unstaged := pathsUnstaged(unstagedSpecs(rest), segmentDir, written)
		paths = slices.DeleteFunc(paths, func(name string) bool { return slices.Contains(unstaged, name) })
	}
	if action.All {
		paths = slices.Concat(paths, changedPaths(dir), written.tracked([]string{wholeRepository}, dir))
	}
	if len(action.Paths) == 0 {
		return paths
	}
	specs := append([]string{"--"}, action.Paths...)
	added := append(untrackedPaths(dir, specs...), written.matching(action.Paths, dir)...)
	added = append(added, missingFiles(action.Paths, dir, written.root)...)
	paths = slices.DeleteFunc(paths, func(name string) bool { return !slices.Contains(added, name) })
	return slices.Concat(paths, changedPaths(dir, append([]string{"HEAD"}, specs...)...), written.tracked(action.Paths, dir))
}

const wholeRepository = ":/"

type addCommand struct {
	specs                        []string
	trackedOnly, includesIgnored bool
}

func readAddCommand(words []string) (add addCommand) {
	if words[0] != "add" && words[0] != "stage" {
		return add
	}
	everything := false
	for _, arg := range shellscript.ExpandAlternatives(words[1:]) {
		flagged := func(long, short string) bool {
			return arg == long || !strings.HasPrefix(arg, "--") && strings.Contains(arg, short)
		}
		switch {
		case strings.Contains(arg, shellscript.Unresolved):
		case !strings.HasPrefix(arg, "-"):
			add.specs = append(add.specs, arg)
		default:
			add.trackedOnly = add.trackedOnly || flagged("--update", "u")
			add.includesIgnored = add.includesIgnored || flagged("--force", "f")
			everything = everything || flagged("--all", "A")
		}
	}
	if len(add.specs) == 0 && (add.trackedOnly || everything) {
		add.specs = []string{wholeRepository}
	}
	return add
}

func pathsAdded(add addCommand, dir string, written writtenFiles) []string {
	if len(add.specs) == 0 {
		return nil
	}
	specs := append([]string{"--"}, add.specs...)
	if add.trackedOnly {
		return slices.Concat(changedPaths(dir, specs...), changedPaths(dir, append([]string{"--cached", "--diff-filter=ad"}, specs...)...), written.tracked(add.specs, dir))
	}
	created := append(written.matching(add.specs, dir), missingFiles(add.specs, dir, written.root)...)
	others := specs
	if !add.includesIgnored {
		others = append([]string{"--exclude-standard"}, specs...)
		if len(created) > 0 {
			ignored := gitPaths(written.root, created, "check-ignore", "-z", "--stdin")
			created = slices.DeleteFunc(created, func(name string) bool { return slices.Contains(ignored, name) })
		}
	}
	return slices.Concat(changedPaths(dir, specs...), changedPaths(dir, append([]string{"--cached"}, specs...)...), untrackedPaths(dir, others...), created)
}

func pathsUnstaged(specs []string, dir string, written writtenFiles) []string {
	if len(specs) == 0 {
		return nil
	}
	args := append([]string{"--"}, specs...)
	return slices.Concat(changedPaths(dir, append([]string{"--cached"}, args...)...), changedPaths(dir, args...), untrackedPaths(dir, args...), written.matching(specs, dir))
}

var unstagingCommands = map[string]struct{ required, allowed []string }{
	"restore": {[]string{"--staged", "-S"}, []string{"--staged", "-S", "--worktree", "-W", "--quiet", "-q", "--"}},
	"reset":   {nil, []string{"--mixed", "--quiet", "-q", "--"}},
	"rm":      {[]string{"--cached"}, []string{"--cached", "-r", "--force", "-f", "--quiet", "-q", "--"}},
}

func unstagedSpecs(words []string) []string {
	flags, known := unstagingCommands[words[0]]
	if !known || flags.required != nil && !slices.ContainsFunc(words, func(word string) bool { return slices.Contains(flags.required, word) }) {
		return nil
	}
	var specs []string
	for i, arg := range words[1:] {
		switch {
		case strings.Contains(arg, shellscript.Unresolved):
			return nil
		case words[0] == "reset" && arg == "HEAD" && !slices.Contains(words[1:i+1], "--"):
		case !strings.HasPrefix(arg, "-"):
			specs = append(specs, arg)
		case !slices.Contains(flags.allowed, arg):
			return nil
		}
	}
	if len(specs) == 0 && words[0] == "reset" {
		return []string{wholeRepository}
	}
	return specs
}

// Files the command writes before it commits, by their path from the root.
type writtenFiles struct {
	root  string
	names []string
}

func (w *writtenFiles) add(files []string) {
	for _, file := range files {
		if name, inside := pathInRepository(w.root, file); inside {
			w.names = append(w.names, name)
		}
	}
}

func (w writtenFiles) matching(specs []string, dir string) []string {
	var names []string
	for _, name := range w.names {
		covered := func(spec string) bool { return specCovers(spec, dir, w.root, name) }
		if slices.ContainsFunc(specs, covered) && !slices.ContainsFunc(specs, func(spec string) bool {
			left, excludes := strings.CutPrefix(strings.Replace(spec, ":^", ":!", 1), ":!")
			return excludes && covered(left)
		}) {
			names = append(names, name)
		}
	}
	return names
}

func (w writtenFiles) tracked(specs []string, dir string) []string {
	names := w.matching(specs, dir)
	if len(names) == 0 {
		return nil
	}
	return gitPaths(w.root, nil, append([]string{"--literal-pathspecs", "ls-files", "-z", "--"}, names...)...)
}

func specCovers(spec, dir, root, name string) bool {
	if spec == wholeRepository {
		return true
	}
	target, inside := pathInRepository(root, shellscript.Resolve(dir, spec))
	if !inside || strings.HasPrefix(spec, ":") {
		return false
	}
	// In a Git pathspec, unlike in the shell, * also matches a slash.
	return target == "." || name == target || strings.HasPrefix(name, target+"/") ||
		strings.Contains(target, "*") && guardPatternMatcher("**/"+strings.ReplaceAll(target, "*", "**"))("/"+name)
}

func pathInRepository(root, file string) (name string, inside bool) {
	if file == root {
		return ".", true
	}
	name, err := filepath.Rel(root, filepath.Join(realFolder(filepath.Dir(file)), filepath.Base(file)))
	return filepath.ToSlash(name), err == nil && name != ".." && !strings.HasPrefix(name, ".."+string(filepath.Separator))
}

// A file named to Git that is neither there nor tracked is one the command
// still has to write, in a way the shell text does not show.
func missingFiles(specs []string, dir, root string) []string {
	var names []string
	for _, spec := range specs {
		if strings.HasPrefix(spec, ":") || strings.ContainsAny(spec, "*?[") {
			continue
		}
		file := shellscript.Resolve(dir, spec)
		if _, err := os.Lstat(file); err == nil {
			continue
		}
		if name, inside := pathInRepository(root, file); inside && len(gitPaths(root, nil, "--literal-pathspecs", "ls-files", "-z", "--", name)) == 0 {
			names = append(names, name)
		}
	}
	return names
}

func filesWrittenBy(run shellscript.Command, dir string) []string {
	words := shellscript.ExpandAlternatives(run.Words)
	var files []string
	switch name, args := path.Base(words[0]), words[1:]; name {
	case "tee", "touch":
		files = operands(args)
	case "sed", "perl":
		if slices.ContainsFunc(args, func(arg string) bool {
			return strings.HasPrefix(arg, "--in-place") || strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.Contains(arg, "i")
		}) {
			files = existingFiles(operands(args), dir)
		}
	case "cp", "mv":
		files = copyDestinations(args, dir)
	}
	if run.Output != "" {
		files = append(files, run.Output)
	}
	resolved := []string{}
	for _, file := range files {
		if !strings.Contains(file, shellscript.Unresolved) {
			resolved = append(resolved, shellscript.Resolve(dir, file))
		}
	}
	return resolved
}

func operands(args []string) []string {
	return slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == "" || strings.HasPrefix(arg, "-") })
}

func existingFiles(names []string, dir string) []string {
	var files []string
	for _, name := range names {
		found, _ := filepath.Glob(shellscript.Resolve(dir, name))
		files = append(files, found...)
	}
	return files
}

func copyDestinations(args []string, dir string) []string {
	names := operands(shellscript.ExpandAlternatives(args))
	if len(names) < 2 || slices.ContainsFunc(names, func(name string) bool { return strings.Contains(name, shellscript.Unresolved) }) {
		return nil
	}
	sources, target := names[:len(names)-1], shellscript.Resolve(dir, names[len(names)-1])
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		return []string{target}
	}
	files := []string{}
	for _, source := range sources {
		files = append(files, filepath.Join(target, filepath.Base(source)))
	}
	return files
}
