package undo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/config"
)

// repository is the user's; Hunkyard only reads it.
type repository struct {
	Root         string `json:"root"`
	GitDir       string `json:"git_dir"`
	CommonDir    string `json:"common_dir"`
	ObjectFormat string `json:"object_format"`
}

var errNoRepository = errors.New("not in a Git working tree")

// Variables that point Git at another repository than the one the folder is in.
var repositoryVariables = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_PREFIX", "GIT_NAMESPACE",
	"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS",
}

func environmentWithout(isDropped func(name string) bool, added ...string) []string {
	kept := slices.DeleteFunc(os.Environ(), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return isDropped(name)
	})
	return append(kept, added...)
}

func runGit(ctx context.Context, dir string, environment []string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, environment, bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func findRepository(cwd string) (repository, error) {
	environment := environmentWithout(func(name string) bool { return slices.Contains(repositoryVariables, name) })
	out, err := runGit(context.Background(), cwd, environment, nil,
		"rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir", "--show-object-format")
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return repository{}, fmt.Errorf("%w (%w)", errNoRepository, err)
	}
	if err != nil {
		return repository{}, err
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 4 {
		return repository{}, fmt.Errorf("the path of the repository at %q has a line break", cwd)
	}
	return repository{Root: filepath.FromSlash(lines[0]), GitDir: lines[1], CommonDir: lines[2], ObjectFormat: lines[3]}, nil
}

// git names the repository explicitly, because a command can delete .git and Git would
// then find the repository around it.
func (r repository) git(ctx context.Context, args ...string) ([]byte, error) {
	environment := environmentWithout(func(name string) bool { return slices.Contains(repositoryVariables, name) },
		"GIT_DIR="+r.GitDir, "GIT_COMMON_DIR="+r.CommonDir, "GIT_WORK_TREE="+r.Root, "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1")
	return runGit(ctx, r.Root, environment, nil, append([]string{"-c", "core.fsmonitor=false"}, args...)...)
}

// store holds what Hunkyard recorded of one working tree:
//
//	repository.json  the working tree, and why it is skipped
//	git/             a repository of its own, with the index and the objects
//	running/         a file for each command that has not reported back
//	entries/         a file for each entry
type store struct{ home, key string }

type description struct {
	repository
	Skipped string `json:"skipped,omitempty"`
}

func undoFolder(home string) string { return filepath.Join(home, ".hunkyard", "undo") }

func storeOf(home string, repo repository) store {
	sum := sha256.Sum256([]byte(repo.Root))
	return store{home, hex.EncodeToString(sum[:6])}
}

func (s store) path(elements ...string) string {
	return filepath.Join(append([]string{undoFolder(s.home), s.key}, elements...)...)
}

func (s store) lock() (func(), error) {
	return config.LockFile(filepath.Join(s.home, ".hunkyard", "locks", "undo-"+s.key+".lock"))
}

func (s store) describe() (description, error) {
	var described description
	err := readJSON(s.path("repository.json"), &described)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return described, err
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.Replace(path, data, 0o600)
}

// git runs in the store's own repository, so that nothing it writes can reach the user's,
// and without the user's configuration, whose filters are programs.
func (s store) git(ctx context.Context, root string, stdin []byte, args ...string) ([]byte, error) {
	return runGit(ctx, root, append(isolatedEnvironment(), "GIT_DIR="+s.path("git"), "GIT_WORK_TREE="+root), stdin, args...)
}

func isolatedEnvironment() []string {
	return environmentWithout(func(name string) bool { return strings.HasPrefix(name, "GIT_") },
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_ATTR_NOSYSTEM=1",
		"GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1")
}

// info/attributes outranks every .gitattributes, so files are recorded byte for byte.
const exactContents = "* -text !eol -ident !filter !working-tree-encoding\n"

const fileSystemSettings = `^core\.(filemode|symlinks|ignorecase|precomposeunicode)$`

var isSwitchValue = regexp.MustCompile(`^[a-z0-9]+$`).MatchString

// createGitFolder returns false when it exists. A crash leaves none that is half made.
func (s store) createGitFolder(ctx context.Context, repo repository) (bool, error) {
	if _, err := os.Stat(s.path("git")); err == nil {
		return false, nil
	}
	unfinished := s.path("git.unfinished")
	if err := errors.Join(os.RemoveAll(unfinished), os.MkdirAll(s.path(), 0o700), os.Chmod(undoFolder(s.home), 0o700)); err != nil {
		return false, err
	}
	if _, err := runGit(ctx, s.path(), isolatedEnvironment(), nil,
		"init", "--quiet", "--bare", "--template=", "--object-format="+repo.ObjectFormat, unfinished); err != nil {
		return false, err
	}
	// Losing a snapshot to a power cut is fine: restoring checks every object it reads.
	var settings strings.Builder
	settings.WriteString("[core]\n\tfsync = none\n")
	configured, _ := repo.git(ctx, "config", "--null", "--get-regexp", fileSystemSettings)
	for setting := range strings.SplitSeq(string(configured), "\x00") {
		name, value, _ := strings.Cut(setting, "\n")
		if isSwitchValue(value) {
			fmt.Fprintf(&settings, "\t%s = %s\n", strings.TrimPrefix(name, "core."), value)
		}
	}
	configFile, err := os.OpenFile(filepath.Join(unfinished, "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return false, err
	}
	_, err = configFile.WriteString(settings.String())
	err = errors.Join(err, configFile.Close(),
		os.MkdirAll(filepath.Join(unfinished, "info"), 0o700),
		os.WriteFile(filepath.Join(unfinished, "info", "attributes"), []byte(exactContents), 0o600),
		os.MkdirAll(filepath.Join(unfinished, "objects", "info"), 0o700),
		os.WriteFile(filepath.Join(unfinished, "objects", "info", "alternates"), []byte(filepath.Join(repo.CommonDir, "objects")+"\n"), 0o600))
	if err != nil {
		return false, err
	}
	return true, os.Rename(unfinished, s.path("git"))
}
