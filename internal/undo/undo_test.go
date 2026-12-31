//go:build !windows

package undo

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func TestMain(m *testing.M) { os.Exit(testutil.RunWithTempHome(m)) }

// agent runs shell commands between the two hooks, as a host does.
type agent struct {
	*testing.T
	home, cwd string
	calls     int
}

func newAgent(t *testing.T, gitInit ...string) *agent {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &agent{T: t, home: t.TempDir(), cwd: root}
	a.git(append([]string{"init", "-q", "-b", "main"}, gitInit...)...)
	a.git("config", "user.email", "test@example.com")
	a.git("config", "user.name", "Test")
	return a
}

func (a *agent) git(args ...string) string { a.Helper(); return testutil.Git(a.T, a.cwd, args...) }

func (a *agent) shell(command string) {
	a.Helper()
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = a.cwd
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		a.Logf("%s: %v\n%s", command, err, out)
	}
}

func (a *agent) call(command string) toolhooks.Call {
	a.calls++
	input, _ := json.Marshal(map[string]string{"command": command})
	return toolhooks.Call{Host: tools.Claude, Session: "s", Cwd: a.cwd, Tool: "Bash", Input: input, ToolUseID: fmt.Sprint("call-", a.calls)}
}

func (a *agent) before(call toolhooks.Call) {
	a.Helper()
	call.Event = toolhooks.PreToolUse
	if reply, err := Handle(a.home, call); err != nil || reply != (toolhooks.Reply{}) {
		a.Fatalf("before the command: %+v, %v", reply, err)
	}
}

func (a *agent) after(call toolhooks.Call) *toolhooks.Undo {
	a.Helper()
	call.Event = toolhooks.PostToolUse
	reply, err := Handle(a.home, call)
	if err != nil {
		a.Fatalf("after the command: %v", err)
	}
	return reply.Undo
}

func (a *agent) run(command string) *toolhooks.Undo {
	a.Helper()
	call := a.call(command)
	a.before(call)
	a.shell(command)
	return a.after(call)
}

func (a *agent) mustRun(command string, files int) string {
	a.Helper()
	recorded := a.run(command)
	if recorded == nil || recorded.Files != files {
		a.Fatalf("%q recorded %+v, want %d files", command, recorded, files)
	}
	return recorded.ID
}

func (a *agent) undo(id string) Restoration {
	a.Helper()
	done, err := Restore(a.home, id)
	if err != nil {
		a.Fatalf("undo: %v", err)
	}
	return done
}

func (a *agent) write(name, contents string) {
	a.Helper()
	testutil.WriteFile(a.T, filepath.Join(a.cwd, name), contents)
}

func (a *agent) commit() {
	a.Helper()
	a.git("add", "-A")
	a.git("commit", "-qm", "work")
}

// contents describes every file outside .git: its type, permissions and bytes.
func (a *agent) contents() string {
	a.Helper()
	var described []string
	err := filepath.WalkDir(a.cwd, func(path string, found os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if found.Name() == ".git" {
			if found.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if found.IsDir() {
			return nil
		}
		info, err := found.Info()
		if err != nil {
			return err
		}
		var data []byte
		if info.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(path)
			data = []byte(target)
		} else if data, err = os.ReadFile(path); err != nil {
			return err
		}
		described = append(described, fmt.Sprintf("%q %v %q", strings.TrimPrefix(path, a.cwd), info.Mode(), data))
		return nil
	})
	if err != nil {
		a.Fatal(err)
	}
	slices.Sort(described)
	return strings.Join(described, "\n")
}

func (a *agent) expect(want string) {
	a.Helper()
	if got := a.contents(); got != want {
		a.Fatalf("the working tree is\n%s\n\nwant\n%s", got, want)
	}
}

func (a *agent) entryIDs() []string {
	a.Helper()
	listing, err := List(a.home, a.cwd)
	if err != nil {
		a.Fatal(err)
	}
	ids := []string{}
	for _, summary := range listing.Entries {
		ids = append(ids, summary.ID)
	}
	return ids
}

// repositoryState is everything of the user's repository that undo must leave alone.
func (a *agent) repositoryState() string {
	a.Helper()
	var state strings.Builder
	err := filepath.WalkDir(filepath.Join(a.cwd, ".git"), func(path string, found os.DirEntry, err error) error {
		if err != nil || found.IsDir() {
			return err
		}
		info, err := found.Info()
		data, readErr := os.ReadFile(path)
		fmt.Fprintf(&state, "%s %v %x\n", path, info.ModTime(), data)
		return errors.Join(err, readErr)
	})
	if err != nil {
		a.Fatal(err)
	}
	return state.String()
}

func TestUndoBringsBackWhatACommandChanged(t *testing.T) {
	for name, test := range map[string]struct {
		setup, command string
		files          int
	}{
		"deleted":              {"", "rm tracked.txt new.txt", 2},
		"added":                {"", "mkdir -p out/deep && echo x > out/deep/a && echo y > b", 2},
		"modified":             {"", "echo changed > tracked.txt", 1},
		"renamed":              {"", "mv tracked.txt elsewhere.txt", 2},
		"executable bit":       {"", "chmod +x tracked.txt && chmod -x run.sh", 2},
		"failed command":       {"", "rm tracked.txt; exit 3", 1},
		"symlinks":             {"ln -s tracked.txt link", "ln -sf new.txt link && rm run.sh && ln -s /etc run.sh", 2},
		"file to folder":       {"", "rm tracked.txt && mkdir tracked.txt && echo x > tracked.txt/inside", 2},
		"folder to file":       {"", "rm -r folder && echo x > folder", 3},
		"folder to symlink":    {"mkdir other", "rm -r folder && ln -s other folder", 3},
		"symlink to folder":    {"ln -s folder link", "rm link && mkdir link && echo x > link/one", 2},
		"odd names":            {`printf a > "$(printf 'line\nbreak')"; printf b > "$(printf 'invalid\377')"; printf c > '"quoted" ü -x'; printf d > -- 2>/dev/null; printf e > ':(top)*'`, `rm -f -- *`, 8},
		"reset":                {"echo staged > tracked.txt; git add tracked.txt; echo more >> run.sh", "git reset -q --hard", 2},
		"tracked but ignored":  {"echo '*.log' > .gitignore; echo 1 > a.log; git add -f a.log", "rm a.log", 1},
		"private file":         {"echo secret > secret; chmod 600 secret", "rm secret", 1},
		"private replacement":  {"echo secret > secret; chmod 600 secret", "echo other > secret", 1},
		"empty file":           {": > empty", "rm empty", 1},
		"git removed the file": {"", "git rm -qf tracked.txt", 1},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAgent(t)
			a.write("tracked.txt", "tracked\n")
			a.write("run.sh", "#!/bin/sh\n")
			a.write("folder/one", "1")
			a.write("folder/two", "2")
			a.shell("chmod +x run.sh")
			a.commit()
			a.write("new.txt", "untracked\n")
			a.shell(test.setup)
			before := a.contents()
			id := a.mustRun(test.command, test.files)
			after := a.contents()
			repository := a.repositoryState()
			undone := a.undo(id)
			a.expect(before)
			if undone.Restored != test.files {
				t.Errorf("restored %d files, want %d", undone.Restored, test.files)
			}
			if got := a.entryIDs(); !slices.Equal(got, []string{undone.Undo}) {
				t.Errorf("entries after the undo = %v, want only %s", got, undone.Undo)
			}
			a.undo(undone.Undo)
			a.expect(after)
			if a.repositoryState() != repository {
				t.Error("undo changed the user's repository")
			}
		})
	}
}

func TestSnapshotsLeaveTheRepositoryAlone(t *testing.T) {
	a := newAgent(t)
	a.write("staged.txt", "one\n")
	a.commit()
	a.write("staged.txt", "two\n")
	a.git("add", "staged.txt")
	a.write("staged.txt", "three\n")
	a.write("new.txt", "new\n")
	repository := a.repositoryState()
	id := a.mustRun("rm staged.txt new.txt", 2)
	a.undo(id)
	if a.repositoryState() != repository {
		t.Error("the user's repository changed")
	}
}

func TestACommandWithoutChangesKeepsNothing(t *testing.T) {
	a := newAgent(t)
	a.write("a.txt", "a")
	for _, command := range []string{"ls", "touch a.txt", "echo b > a.txt; printf a > a.txt", "echo x > /dev/null"} {
		if recorded := a.run(command); recorded != nil {
			t.Errorf("%q recorded %+v", command, recorded)
		}
	}
	if ids := a.entryIDs(); len(ids) != 0 {
		t.Errorf("entries = %v", ids)
	}
	if left, _ := filepath.Glob(filepath.Join(undoFolder(a.home), "*", "running", "*")); len(left) != 0 {
		t.Errorf("still running: %v", left)
	}
}

func TestUndoRefusesWorkDoneSince(t *testing.T) {
	for name, test := range map[string]struct{ command, later, changed string }{
		"edited":                     {"echo x > a.txt; rm b.txt", "echo mine > a.txt", "a.txt"},
		"created where one was":      {"rm b.txt; echo x > a.txt", "echo mine > b.txt", "b.txt"},
		"edited an added file":       {"echo x > new; rm b.txt", "echo mine >> new", "new"},
		"deleted":                    {"echo x > a.txt; rm b.txt", "rm a.txt", "a.txt"},
		"made executable":            {"echo x > a.txt; rm b.txt", "chmod +x a.txt", "a.txt"},
		"replaced by a link":         {"echo x > a.txt; rm b.txt", "ln -sf /etc/hosts a.txt", "a.txt"},
		"a folder with a file":       {"rm b.txt", "mkdir b.txt; echo mine > b.txt/mine", "b.txt"},
		"a parent became a link":     {"rm -r dir; echo x > a.txt", "mkdir elsewhere; ln -s elsewhere dir", "dir/c.txt"},
		"a parent left the folder":   {"rm -r dir", "ln -s \"$OUTSIDE\" dir", "dir/c.txt"},
		"a parent became a file":     {"rm -r dir", "echo mine > dir", "dir/c.txt"},
		"a file beside a new folder": {"rm b.txt; mkdir b.txt; echo x > b.txt/x", "echo mine > b.txt/mine", "b.txt"},
	} {
		t.Run(name, func(t *testing.T) {
			outside := t.TempDir()
			t.Setenv("OUTSIDE", outside)
			a := newAgent(t)
			a.write("a.txt", "a\n")
			a.write("b.txt", "b\n")
			a.write("dir/c.txt", "c\n")
			a.commit()
			recorded := a.run(test.command)
			if recorded == nil {
				t.Fatal("nothing recorded")
			}
			a.shell(test.later)
			now := a.contents()
			_, err := Restore(a.home, recorded.ID)
			var changed *ChangedSinceError
			if !errors.As(err, &changed) || !slices.Equal(changed.Paths, []Path{Path(test.changed)}) {
				t.Fatalf("undo returned %v, want %s changed since", err, test.changed)
			}
			a.expect(now)
			if left, _ := os.ReadDir(outside); len(left) != 0 {
				t.Errorf("undo wrote outside the repository: %v", left)
			}
			if ids := a.entryIDs(); !slices.Equal(ids, []string{recorded.ID}) {
				t.Errorf("entries = %v", ids)
			}
		})
	}
}

func TestUndoLeavesOtherWorkAlone(t *testing.T) {
	a := newAgent(t)
	a.write("a.txt", "a\n")
	a.write("notes.txt", "notes\n")
	id := a.mustRun("rm a.txt", 1)
	a.write("notes.txt", "more\n")
	a.write("later.txt", "later\n")
	a.undo(id)
	for name, want := range map[string]string{"a.txt": "a\n", "notes.txt": "more\n", "later.txt": "later\n"} {
		if got, _ := os.ReadFile(filepath.Join(a.cwd, name)); string(got) != want {
			t.Errorf("%s = %q", name, got)
		}
	}
}

func TestFilesThatWereIgnoredAreNeverAdded(t *testing.T) {
	for name, command := range map[string]string{
		"rules deleted":     "rm .gitignore",
		"rules changed":     "echo nothing > .gitignore",
		"nested rules":      "rm venv/.gitignore .gitignore",
		"added by force":    "rm .gitignore; git add -f .env modules",
		"folder is touched": "rm .gitignore; echo new > modules/new",
		"nested repository": "rm .gitignore; rm -rf vendor/.git",
	} {
		t.Run(name, func(t *testing.T) {
			a := newAgent(t)
			a.write(".gitignore", ".env\nmodules/\n*.log\n")
			a.commit()
			a.write(".env", "KEY=1\n")
			a.write("modules/lib/index.js", "x")
			a.write("logs/a.log", "x")
			a.write("venv/.gitignore", "*\n")
			a.write("venv/lib", "x")
			a.write("vendor/file", "x")
			a.shell("git init -q vendor")
			recorded := a.run(command)
			if recorded == nil {
				t.Fatal("nothing recorded")
			}
			a.undo(recorded.ID)
			for _, kept := range []string{".env", "modules/lib/index.js", "logs/a.log", "venv/lib", "vendor/file"} {
				if _, err := os.Stat(filepath.Join(a.cwd, kept)); err != nil {
					t.Errorf("undo lost %s", kept)
				}
			}
			if rules, _ := os.ReadFile(filepath.Join(a.cwd, ".gitignore")); string(rules) != ".env\nmodules/\n*.log\n" {
				t.Errorf(".gitignore = %q", rules)
			}
		})
	}
}

func TestNewFilesBesideIgnoredOnesAreCovered(t *testing.T) {
	a := newAgent(t)
	a.write(".gitignore", "*.log\n")
	a.write("logs/a.log", "x")
	before := a.contents()
	a.undo(a.mustRun("echo x > logs/b.txt", 1))
	a.expect(before)
}

func TestNewlyIgnoredFilesAreNotDeleted(t *testing.T) {
	a := newAgent(t)
	a.write("notes.txt", "notes\n")
	a.write("pkg/a", "a\n")
	before := a.contents()
	id := a.mustRun("echo notes.txt > .gitignore; git init -q pkg", 1)
	a.undo(id)
	a.expect(before)
	id = a.mustRun("echo notes.txt > .gitignore; echo changed > notes.txt", 2)
	a.undo(id)
	a.expect(before)
}

func TestContentsAreExactAndFiltersDoNotRun(t *testing.T) {
	a := newAgent(t)
	marker := filepath.Join(t.TempDir(), "ran")
	a.write(".gitattributes", "*.txt text=auto eol=crlf\n*.bin filter=lfs\n*.id ident\n*.u16 working-tree-encoding=UTF-16\n")
	a.write("dos.txt", "one\r\ntwo\r\n")
	a.write("mixed.txt", "one\r\ntwo\n")
	a.write("large.bin", "contents")
	a.write("a.id", "$Id: 123 $\n")
	a.write("wide.u16", "\xff\xfea\x00\n\x00")
	a.git("config", "core.autocrlf", "true")
	for _, direction := range []string{"clean", "smudge", "process"} {
		a.git("config", "filter.lfs."+direction, "touch '"+marker+"'; cat")
	}
	a.git("config", "filter.lfs.required", "true")
	before := a.contents()
	id := a.mustRun("rm dos.txt mixed.txt large.bin a.id wide.u16", 5)
	a.undo(id)
	a.expect(before)
	if _, err := os.Stat(marker); err == nil {
		t.Error("a filter program ran")
	}
}

func TestRepositoryKinds(t *testing.T) {
	t.Run("without commits, below the root", func(t *testing.T) {
		a := newAgent(t)
		a.write("sub/a", "a")
		a.write("b", "b")
		before := a.contents()
		root := a.cwd
		a.cwd = filepath.Join(root, "sub")
		id := a.mustRun("rm a ../b", 2)
		a.cwd = root
		a.undo(id)
		a.expect(before)
	})
	t.Run("SHA-256", func(t *testing.T) {
		a := newAgent(t, "--object-format=sha256")
		a.write("a", "a")
		a.commit()
		before := a.contents()
		a.undo(a.mustRun("rm a; echo b > b", 2))
		a.expect(before)
	})
	t.Run("linked worktree", func(t *testing.T) {
		a := newAgent(t)
		a.write("a", "a")
		a.commit()
		main := a.cwd
		linked := filepath.Join(t.TempDir(), "linked")
		a.git("worktree", "add", "-q", linked)
		a.cwd = linked
		before := a.contents()
		id := a.mustRun("rm a", 1)
		a.cwd = main
		if ids := a.entryIDs(); len(ids) != 0 {
			t.Errorf("the main working tree lists %v", ids)
		}
		a.write("a", "main")
		a.undo(id)
		a.cwd = linked
		a.expect(before)
	})
	t.Run("submodule", func(t *testing.T) {
		library := newAgent(t)
		library.write("lib", "lib")
		library.commit()
		a := newAgent(t)
		a.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", library.cwd, "sub")
		a.write("a", "a")
		a.commit()
		id := a.mustRun("rm a; echo changed > sub/lib; echo new > sub/new", 1)
		a.undo(id)
		for name, want := range map[string]string{"a": "a", "sub/lib": "changed\n", "sub/new": "new\n"} {
			if got, _ := os.ReadFile(filepath.Join(a.cwd, name)); string(got) != want {
				t.Errorf("%s = %q, want %q", name, got, want)
			}
		}
	})
	t.Run("a repository without commits inside", func(t *testing.T) {
		a := newAgent(t)
		a.write("a", "a")
		a.shell("git init -q inner; echo x > inner/x")
		before := a.contents()
		a.undo(a.mustRun("rm a", 1))
		a.expect(before)
	})
	t.Run("no repository", func(t *testing.T) {
		a := &agent{T: t, home: t.TempDir(), cwd: t.TempDir()}
		if recorded := a.run("echo x > x"); recorded != nil {
			t.Errorf("recorded %+v", recorded)
		}
		if _, err := List(a.home, a.cwd); !errors.Is(err, errNoRepository) {
			t.Errorf("List returned %v", err)
		}
	})
	t.Run("a command that deletes .git", func(t *testing.T) {
		outer := newAgent(t)
		outer.write("outer", "outer")
		outer.write("inner/a", "a")
		outer.shell("git init -q inner")
		a := &agent{T: t, home: outer.home, cwd: filepath.Join(outer.cwd, "inner")}
		call := a.call("rm -rf .git a")
		a.before(call)
		a.shell("rm -rf .git a")
		call.Event = toolhooks.PostToolUse
		if reply, err := Handle(a.home, call); err == nil || reply.Undo != nil {
			t.Errorf("replied %+v, %v", reply, err)
		}
	})
}

func TestLargeAndUnreadableFilesAreNamed(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read every file")
	}
	a := newAgent(t)
	a.write("a", "a")
	a.write("locked", "x")
	a.shell(fmt.Sprintf("chmod 000 locked; truncate -s %d large", fileMaxBytes+1))
	if recorded := a.run("ls"); recorded != nil {
		t.Errorf("ls recorded %+v", recorded)
	}
	id := a.mustRun("rm -f a large locked", 1)
	summary, err := Find(a.home, id)
	if err != nil || !slices.Equal(summary.Unrecorded, []Path{"large", "locked"}) {
		t.Errorf("not recorded = %v, %v", summary.Unrecorded, err)
	}
	a.undo(id)
}

func TestOverlappingCommandsAreOneEntry(t *testing.T) {
	for name, order := range map[string]string{"staggered": "first", "nested": "second"} {
		t.Run(name, func(t *testing.T) {
			a := newAgent(t)
			a.write("a", "a")
			before := a.contents()
			first, second := a.call("first"), a.call("second")
			second.Host = tools.Codex
			a.before(first)
			a.write("one", "1")
			a.before(second)
			a.write("two", "2")
			early, late := first, second
			if order == "second" {
				early, late = second, first
			}
			shown := a.after(early)
			a.write("three", "3")
			merged := a.after(late)
			if merged == nil || merged.Files != 3 || merged.ID != shown.ID {
				t.Fatalf("%+v then %+v, want one entry of 3 files", shown, merged)
			}
			if ids := a.entryIDs(); !slices.Equal(ids, []string{shown.ID}) {
				t.Errorf("entries = %v", ids)
			}
			a.undo(shown.ID)
			a.expect(before)
		})
	}
}

func TestThreeOverlappingCommandsKeepTheirIDs(t *testing.T) {
	a := newAgent(t)
	long := a.call("long")
	a.before(long)
	one, two := a.mustRun("echo 1 > one", 1), a.mustRun("echo 2 > two", 1)
	a.shell("echo 3 > three")
	if merged := a.after(long); merged == nil || merged.Files != 3 {
		t.Fatalf("merged = %+v", merged)
	}
	for _, id := range []string{one, two} {
		if found, err := Find(a.home, id); err != nil || len(found.Files) != 3 {
			t.Errorf("%s = %+v, %v", id, found, err)
		}
	}
}

// Codex sends no PostToolUse for a call that another hook denied.
func TestACommandThatNeverReportsBackClaimsNothing(t *testing.T) {
	a := newAgent(t)
	a.write("mine", "1")
	for _, host := range []tools.Host{tools.Claude, tools.Codex} {
		denied := a.call("denied")
		denied.Host = host
		a.before(denied)
	}
	a.shell("echo x > unclaimed")
	a.write("mine", "2")
	first := a.mustRun("echo y > one", 1)
	a.write("mine", "3")
	second := a.mustRun("echo z > two", 1)
	if ids := a.entryIDs(); !slices.Equal(ids, []string{second, first}) {
		t.Errorf("entries = %v, want %s and %s", ids, second, first)
	}
	before := a.contents()
	a.undo(second)
	a.undo(first)
	for name, want := range map[string]string{"mine": "3", "unclaimed": "x\n"} {
		if got, _ := os.ReadFile(filepath.Join(a.cwd, name)); string(got) != want {
			t.Errorf("%s = %q, want %q; before the undo\n%s", name, got, want, before)
		}
	}
}

func TestCallsWithoutAnID(t *testing.T) {
	a := newAgent(t)
	call := toolhooks.Call{Host: tools.Codex, Session: "s", Cwd: a.cwd, Tool: "shell", Input: json.RawMessage(`{"command": ["rm", "a"]}`)}
	a.write("a", "a")
	a.before(call)
	a.write("mine", "mine")
	a.before(call)
	a.shell("rm a")
	compact := call
	compact.Input = json.RawMessage(`{"command":["rm","a"]}`)
	recorded := a.after(compact)
	if recorded == nil || recorded.Files != 1 {
		t.Fatalf("recorded %+v, want the later of two equal commands", recorded)
	}
}

func TestOtherToolsAndUnknownCallsAreIgnored(t *testing.T) {
	a := newAgent(t)
	call := a.call("x")
	call.Tool = "Edit"
	a.before(call)
	a.write("a", "a")
	if recorded := a.after(call); recorded != nil {
		t.Errorf("Edit recorded %+v", recorded)
	}
	if recorded := a.after(a.call("never announced")); recorded != nil {
		t.Errorf("an unknown call recorded %+v", recorded)
	}
}

func TestTheSessionCanLeaveItsFolder(t *testing.T) {
	a := newAgent(t)
	a.write("a", "a")
	call := a.call("rm a; cd /")
	a.before(call)
	a.shell("rm a")
	call.Cwd = t.TempDir()
	if recorded := a.after(call); recorded == nil || recorded.Files != 1 {
		t.Errorf("recorded %+v", recorded)
	}
}

func TestAnUndoThatCrashedCanBeFinishedOrTakenBack(t *testing.T) {
	setup := func(t *testing.T) (a *agent, before, after, id string) {
		a = newAgent(t)
		a.write("a", "a")
		a.write("b", "b")
		before = a.contents()
		id = a.mustRun("echo x > a; rm b; echo c > c", 3)
		after = a.contents()
		// A crash keeps the entry, its saved reversal and the staged files.
		s, recorded, err := findEntry(a.home, id)
		if err != nil {
			t.Fatal(err)
		}
		undone := a.undo(id)
		if err := writeJSON(s.entryFile(id), recorded); err != nil {
			t.Fatal(err)
		}
		a.shell("rm b; echo c > c; mkdir .hunkyard-undo-" + id + "; echo '*' > .hunkyard-undo-" + id + "/.gitignore")
		return a, before, after, map[bool]string{true: id, false: undone.Undo}[strings.HasSuffix(t.Name(), "finished")]
	}
	t.Run("finished", func(t *testing.T) {
		a, before, _, id := setup(t)
		if done := a.undo(id); done.Restored != 2 {
			t.Errorf("restored %d files, want the remaining 2", done.Restored)
		}
		a.expect(before)
	})
	t.Run("taken back", func(t *testing.T) {
		a, _, after, id := setup(t)
		a.undo(id)
		a.shell("rm -r .hunkyard-undo-*")
		a.expect(after)
	})
}

func TestMissingContentsChangeNothing(t *testing.T) {
	a := newAgent(t)
	a.write("a", "a")
	a.write("b", "b")
	id := a.mustRun("rm a b", 2)
	s, recorded, err := findEntry(a.home, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.objectFile(recorded.Changes[1].Before.Object)); err != nil {
		t.Fatal(err)
	}
	now := a.contents()
	if _, err := Restore(a.home, id); err == nil || !strings.Contains(err.Error(), "b: ") {
		t.Errorf("undo returned %v", err)
	}
	a.expect(now)
	if ids := a.entryIDs(); !slices.Equal(ids, []string{id}) {
		t.Errorf("entries = %v", ids)
	}
}

func TestADamagedIndexIsRebuilt(t *testing.T) {
	a := newAgent(t)
	a.write("a", "a")
	a.run("ls")
	index, _ := filepath.Glob(filepath.Join(undoFolder(a.home), "*", "git", "index"))
	if len(index) != 1 {
		t.Fatalf("index = %v", index)
	}
	if err := errors.Join(os.WriteFile(index[0], []byte("damaged"), 0o600), os.WriteFile(index[0]+".lock", nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	before := a.contents()
	a.undo(a.mustRun("rm a", 1))
	a.expect(before)
}

func TestSnapshotsArePrivate(t *testing.T) {
	a := newAgent(t)
	a.write("a", "a")
	a.mustRun("rm a", 1)
	info, err := os.Stat(undoFolder(a.home))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("%v, %v", info.Mode(), err)
	}
	if out, err := exec.Command("grep", "-rl", "rm a", undoFolder(a.home)).Output(); err == nil {
		t.Errorf("the command's text is in %s", out)
	}
}

func TestEntriesExpire(t *testing.T) {
	a := newAgent(t)
	a.write("old", "old contents")
	a.write("recent", "recent contents")
	old := a.mustRun("rm old", 1)
	recent := a.mustRun("rm recent", 1)
	s, recorded, err := findEntry(a.home, old)
	if err != nil {
		t.Fatal(err)
	}
	object := s.objectFile(recorded.Changes[0].Before.Object)
	if err := tools.SetOption(tools.File(a.home), tools.UndoKeepDays, "3"); err != nil {
		t.Fatal(err)
	}
	const keptFor = 3 * 24 * time.Hour
	recorded.FinishedAt = time.Now().Add(-keptFor - time.Minute)
	if err := errors.Join(writeJSON(s.entryFile(old), recorded), Sweep(a.home)); err != nil {
		t.Fatal(err)
	}
	if ids := a.entryIDs(); !slices.Equal(ids, []string{recent}) {
		t.Errorf("entries = %v, want %s", ids, recent)
	}
	if _, err := os.Stat(object); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the contents of an expired entry are kept: %v", err)
	}
	a.undo(recent)
	unused := time.Now().Add(-keptFor - time.Minute)
	if err := errors.Join(os.Chtimes(s.path("repository.json"), unused, unused), Sweep(a.home)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an unused repository is kept: %v", err)
	}
}

func TestSnapshotsWorkAfterASweep(t *testing.T) {
	a := newAgent(t)
	a.write("folder/a", "a")
	a.run("ls")
	if err := Sweep(a.home); err != nil {
		t.Fatal(err)
	}
	before := a.contents()
	a.undo(a.mustRun("rm folder/a", 1))
	a.expect(before)
}

func TestTheOldestEntriesMakeRoom(t *testing.T) {
	a := newAgent(t)
	var ids []string
	for _, name := range []string{"one", "two", "three"} {
		a.shell("head -c 100000 /dev/urandom > " + name)
		ids = append(ids, a.mustRun("rm "+name, 1))
	}
	s, _, err := findEntry(a.home, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, room := range []struct {
		maxBytes int64
		kept     []string
	}{{250_000, []string{ids[2], ids[1]}}, {50_000, []string{}}} {
		entries, err := s.entries()
		if err != nil {
			t.Fatal(err)
		}
		sizes, err := s.objectSizes()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.dropOldestBeyond(entries, sizes, room.maxBytes); err != nil {
			t.Fatal(err)
		}
		if got := a.entryIDs(); !slices.Equal(got, room.kept) {
			t.Errorf("with room for %d bytes: %v, want %v", room.maxBytes, got, room.kept)
		}
	}
	a.write("after", "after")
	before := a.contents()
	a.undo(a.mustRun("rm after", 1))
	a.expect(before)
}

func TestACostlyRepositoryIsSkippedUntilCleared(t *testing.T) {
	a := newAgent(t)
	a.write("a", "a")
	repo, err := findRepository(a.cwd)
	if err != nil {
		t.Fatal(err)
	}
	s := storeOf(a.home, repo)
	if err := s.skipWhenTooCostly(repo, tooCostlyError{"too slow"}); err != nil {
		t.Fatal(err)
	}
	if recorded := a.run("rm a"); recorded != nil {
		t.Errorf("recorded %+v", recorded)
	}
	if listing, err := List(a.home, a.cwd); err != nil || listing.Skipped != "too slow" {
		t.Errorf("listing = %+v, %v", listing, err)
	}
	if err := Clear(a.home, a.cwd); err != nil {
		t.Fatal(err)
	}
	a.mustRun("echo b > b", 1)
}

func TestUndoCannotLoseHunkyardsOwnFiles(t *testing.T) {
	a := newAgent(t)
	a.home = a.cwd
	a.write("a", "a")
	a.write(".hunkyard/tools.json", "{}")
	id := a.mustRun("rm a .hunkyard/tools.json", 1)
	a.undo(id)
}
