package commandguard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/denials"
	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func TestMain(m *testing.M) { os.Exit(testutil.RunWithTempHome(m)) }

func bash(t *testing.T, cwd, command string) toolhooks.Call {
	t.Helper()
	input, err := json.Marshal(map[string]any{"command": command, "description": "run"})
	if err != nil {
		t.Fatal(err)
	}
	return toolhooks.Call{Host: tools.Claude, Event: toolhooks.PreToolUse, Session: "s1", Cwd: cwd, Tool: "Bash", Input: input, ToolUseID: "t1"}
}

func reasonFor(t *testing.T, home, cwd, command string) string {
	t.Helper()
	reply, err := Handle(home, bash(t, cwd, command))
	if err != nil {
		t.Fatalf("%q: %v", command, err)
	}
	if reply.Denied == nil {
		return ""
	}
	return reply.Denied.Reason
}

// check takes the reason each command is refused with; an empty one lets it run.
func check(t *testing.T, home, cwd string, want map[string]string) {
	t.Helper()
	for command, reason := range want {
		if got := reasonFor(t, home, cwd, command); got != reason {
			t.Errorf("%q\ngot  %q\nwant %q", command, got, reason)
		}
	}
}

// shop has a remote that holds everything, main.go, notes.md and old.go.
func shop(t *testing.T) (repo string) {
	t.Helper()
	folder := t.TempDir()
	repo = filepath.Join(folder, "shop")
	remote := filepath.Join(folder, "remote.git")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, folder, "init", "-q", "--bare", remote)
	testutil.Git(t, repo, "init", "-q", "-b", "main")
	testutil.Git(t, repo, "config", "user.name", "Test")
	testutil.Git(t, repo, "config", "user.email", "test@example.com")
	for _, name := range []string{"main.go", "notes.md", "old.go"} {
		testutil.WriteFile(t, filepath.Join(repo, name), name+"\n")
	}
	commit(t, repo, "Add shop")
	testutil.Git(t, repo, "remote", "add", "origin", remote)
	testutil.Git(t, repo, "push", "-q", "-u", "origin", "main")
	return repo
}

func commit(t *testing.T, repo, message string) {
	t.Helper()
	testutil.Git(t, repo, "add", "-A")
	testutil.Git(t, repo, "commit", "-q", "-m", message)
}

func edit(t *testing.T, repo string, names ...string) {
	t.Helper()
	for _, name := range names {
		testutil.WriteFile(t, filepath.Join(repo, name), "changed "+name+"\n")
	}
}

func TestCleanTreeHasNothingToLose(t *testing.T) {
	repo := shop(t)
	check(t, t.TempDir(), repo, map[string]string{
		"git reset --hard":                  "",
		"git reset --hard origin/main":      "",
		"git checkout -- .":                 "",
		"git checkout -f main":              "",
		"git restore .":                     "",
		"git clean -fdx":                    "",
		"git stash drop":                    "",
		"git stash clear":                   "",
		"git push --force":                  "",
		"git switch --discard-changes main": "",
	})
	if err := os.Remove(filepath.Join(repo, "old.go")); err != nil {
		t.Fatal(err)
	}
	check(t, t.TempDir(), repo, map[string]string{"git reset --hard": "", "git checkout -- old.go": "", "git restore old.go": ""})
}

func TestUncommittedChanges(t *testing.T) {
	repo := shop(t)
	edit(t, repo, "main.go", "notes.md")
	testutil.Git(t, repo, "add", "notes.md")
	testutil.WriteFile(t, filepath.Join(repo, "new.go"), "new\n")
	testutil.WriteFile(t, filepath.Join(repo, "docs", "guide.md"), "guide\n")
	const one, both = "discards uncommitted changes in 1 file", "discards uncommitted changes in 2 files"
	check(t, t.TempDir(), repo, map[string]string{
		"git reset --hard":                                     both,
		"git reset -q --hard HEAD~1":                           both,
		"git add -A; (git reset --hard)":                       both,
		"if true; then git reset --hard; fi":                   both,
		"bash -c 'git reset --hard'":                           both,
		"env A=1 sudo git reset --hard":                        both,
		"cd docs && git reset --hard":                          both,
		"git -C docs reset --hard":                             both,
		"git --git-dir=.git --work-tree=. reset --hard":        both,
		"cat > x.sh <<'EOF'\ngit reset --hard\nEOF\nsh x.sh":   both,
		"git checkout .":                                       one,
		"git checkout -- main.go":                              one,
		"git checkout main.go":                                 one,
		"git checkout -- notes.md":                             "",
		"git checkout HEAD -- notes.md":                        one,
		"git checkout HEAD notes.md main.go":                   both,
		"for f in main.go old.go; do git checkout -- $f; done": one,
		"git checkout -- old.go":                               "",
		"git checkout -f main":                                 both,
		"git checkout -f -":                                    both,
		"git switch --discard-changes main":                    both,
		"git switch -f main":                                   both,
		"git restore main.go":                                  one,
		"git restore '*.go'":                                   one,
		"git restore --source=HEAD~1 main.go":                  one,
		"git restore -s HEAD notes.md":                         "",
		"git restore --staged --worktree .":                    both,
		"git restore -SW notes.md":                             one,
		"git clean -fd":                                        "deletes 2 untracked files and folders",
		"git clean -f":                                         "deletes 1 untracked file",
		"git clean -qfd docs":                                  "deletes 1 untracked file or folder",
		"git clean -f -e new.go":                               "",
		"git stash && git stash drop":                          both,

		"git stash && git reset --hard origin/main":   "",
		"git stash -u -m wip && git checkout .":       "",
		"git stash push notes.md && git reset --hard": both,
		"git stash; git stash pop; git reset --hard":  both,
		"git reset":                                 "",
		"git reset --soft HEAD~1":                   "",
		"git checkout -bfix":                        "",
		"git checkout -b fix main":                  "",
		"git checkout main":                         "",
		"git checkout --ours main.go":               "",
		"git switch -c fix":                         "",
		"git restore --staged notes.md":             "",
		"git clean -nfd":                            "",
		"git clean -n":                              "",
		"git status && git diff":                    "",
		"git commit -m 'git reset --hard'":          "",
		"echo 'git reset --hard'":                   "",
		"grep -rn 'git reset --hard' .":             "",
		"# git reset --hard":                        "",
		"cat > x.sh <<'EOF'\ngit reset --hard\nEOF": "",
		"cd /nowhere && git reset --hard":           "",
		"cd / && git reset --hard":                  "",
	})
	if status := testutil.Git(t, repo, "status", "--porcelain"); !strings.Contains(status, "new.go") || !strings.Contains(status, "M  notes.md") {
		t.Errorf("a check changed the repository: %q", status)
	}
}

func TestCommitsAndStashes(t *testing.T) {
	repo := shop(t)
	testutil.Git(t, repo, "checkout", "-q", "-b", "sale")
	edit(t, repo, "main.go")
	commit(t, repo, "Start the sale")
	testutil.Git(t, repo, "branch", "copy")
	testutil.Git(t, repo, "checkout", "-q", "main")
	check(t, t.TempDir(), repo, map[string]string{
		"git branch -D sale":                    "",
		"git branch -D sale copy":               "deletes 1 commit that no other branch has",
		"git branch -d sale copy":               "",
		"git branch --delete --force sale copy": "deletes 1 commit that no other branch has",
		"git branch -rD origin/main":            "",
		"git branch -D missing":                 "",
	})
	testutil.Git(t, repo, "checkout", "-q", "sale")
	testutil.Git(t, repo, "push", "-q", "-u", "origin", "sale")
	check(t, t.TempDir(), repo, map[string]string{"git branch -D sale copy": "", "git push -f": ""})

	testutil.Git(t, repo, "commit", "-q", "--amend", "-m", "Begin the sale", "--allow-empty")
	check(t, t.TempDir(), repo, map[string]string{"git push -f": ""})
	edit(t, repo, "notes.md")
	testutil.Git(t, repo, "add", "-A")
	testutil.Git(t, repo, "commit", "-q", "--amend", "-m", "Begin the sale")
	const overwrites = "overwrites 1 commit on origin/sale"
	check(t, t.TempDir(), repo, map[string]string{
		"git push -f":                                overwrites,
		"git push --force origin":                    overwrites,
		"git push --force origin sale":               overwrites,
		"git push -fu origin HEAD":                   overwrites,
		"git push origin +sale":                      overwrites,
		"git push origin main +HEAD:refs/heads/sale": overwrites,
		"git push -f origin main":                    "",
		"git push -f origin sale:other":              "",
		"git push":                                   "",
		"git push --force-with-lease":                "",
		"git push --force-with-lease --force":        overwrites,
		"git push --dry-run --force":                 "",
		"git push -o ci.skip origin sale":            "",
	})

	edit(t, repo, "old.go")
	testutil.Git(t, repo, "stash", "-q")
	testutil.WriteFile(t, filepath.Join(repo, "main.go"), "later\n")
	testutil.Git(t, repo, "stash", "-q")
	check(t, t.TempDir(), repo, map[string]string{
		"git stash drop":                    "deletes 1 stash",
		"git stash drop 'stash@{1}'":        "deletes 1 stash",
		"git stash clear":                   "deletes 2 stashes",
		"git stash apply && git stash drop": "",
		"git stash pop":                     "",
		"git stash list":                    "",
	})
}

func TestRecursiveRemoval(t *testing.T) {
	allTemporary := temporaryFolders
	temporaryFolders = nil
	t.Cleanup(func() { temporaryFolders = allTemporary })
	home := t.TempDir()
	testutil.SetHome(t, home)
	repo := shop(t)
	testutil.WriteFile(t, filepath.Join(repo, "build", "out.txt"), "out\n")
	const everything, homeFolder = "deletes every file on this computer", "deletes your home folder"
	const untracked = "deletes the repository shop with uncommitted changes in 1 file"
	elsewhere, repoInShell := t.TempDir(), filepath.ToSlash(repo)
	check(t, home, repo, map[string]string{
		"rm -rf /":               everything,
		"rm -rf /*":              everything,
		"sudo rm -r -f /":        everything,
		"rm -rf ~":               homeFolder,
		"rm -rf ~/":              homeFolder,
		"rm -rf ~/*":             homeFolder,
		`rm --recursive "$HOME"`: homeFolder,
		"rm -rf " + filepath.ToSlash(filepath.Dir(home)): homeFolder,
		"rm -rf build ~":        homeFolder,
		"rm -rf " + repoInShell: untracked,
		"rm -rf ../shop":        untracked,
		"cd .. && rm -rf shop":  untracked,
		"cd .. && rm -rf *":     untracked,
		"rm -rf *":              untracked,

		"rm -rf build":             "",
		"rm -rf ./build/*":         "",
		"rm -rf /missing":          "",
		"rm -rf $UNKNOWN/build":    "",
		"rm -f main.go":            "",
		"rm ~":                     "",
		"rmdir ~":                  "",
		"docker exec app rm -rf /": "",
		"echo rm -rf /":            "",
	})
	commit(t, repo, "Add the build")
	const unpushed = "deletes the repository shop with 1 unpushed commit"
	check(t, home, elsewhere, map[string]string{"rm -rf " + repoInShell: unpushed, "rm -rf " + repoInShell + "/.git": unpushed, "rm -rf " + repoInShell + "/*": ""})
	temporaryFolders = []string{filepath.Dir(repo)}
	check(t, home, elsewhere, map[string]string{"rm -rf " + repoInShell: ""})
	check(t, home, repo, map[string]string{"rm -rf " + repoInShell: unpushed})
	temporaryFolders = nil
	testutil.Git(t, repo, "push", "-q")
	check(t, home, elsewhere, map[string]string{"rm -rf " + repoInShell: ""})

	link := filepath.Join(elsewhere, "link")
	if err := os.Symlink(home, link); err != nil {
		t.Skip(err)
	}
	check(t, home, elsewhere, map[string]string{"rm -rf link": "", "rm -rf link/*": homeFolder})
}

func TestAllowedOnce(t *testing.T) {
	home, repo := t.TempDir(), shop(t)
	edit(t, repo, "main.go")
	const command = "git reset --hard"
	reply, err := Handle(home, bash(t, repo, command))
	if err != nil || reply.Denied == nil || reply.Denied.ID == "" {
		t.Fatalf("reply = %+v, %v", reply.Denied, err)
	}
	if err := denials.Allow(home, reply.Denied.ID); err != nil {
		t.Fatal(err)
	}
	if reasonFor(t, home, repo, "git reset --hard HEAD") == "" {
		t.Error("another command used the permission")
	}
	if reason := reasonFor(t, home, repo, command); reason != "" {
		t.Errorf("the allowed command was refused: %s", reason)
	}
	again := bash(t, repo, command)
	again.ToolUseID = "t2"
	if reply, _ := Handle(home, again); reply.Denied == nil {
		t.Error("the command ran a second time")
	}
}

func TestAgentCannotAllowItself(t *testing.T) {
	const reason = "only the user can allow a blocked call, switch a guard off, or change the options of a tool"
	check(t, t.TempDir(), t.TempDir(), map[string]string{
		"hunkyard tools allow abc":                       reason,
		"/usr/local/bin/hunkyard tools --json allow abc": reason,
		"go run ./cmd/hunkyard tools allow abc":          reason,
		"$(which hunkyard) tools allow abc":              reason,
		"echo abc | xargs hunkyard tools allow":          reason,
		"echo abc | xargs -I{} hunkyard tools allow {}":  reason,
		"H=hunkyard; T=tools; $H $T allow abc":           reason,
		"timeout 5 hunkyard tools allow abc":             reason,
		"nohup sh -c 'hunkyard tools allow abc'":         reason,
		"eval 'hunkyard tools allow abc'":                reason,
		"hunkyard tools off command-guard":               reason,
		"hunkyard tools off secret-guard --json":         reason,
		"hunkyard tools off command-guard --host codex":  reason,
		"hunkyard tools --host codex off secret-guard":   reason,
		"hunkyard tools --host=codex off secret-guard":   reason,
		"hunkyard tools --host claude allow abc":         reason,
		"hunkyard tools --host codex off copy":           "",
		"hunkyard tools off copy":                        "",
		"hunkyard tools notify https://example.com/hook": reason,
		"hunkyard tools notify --clear":                  reason,
		"hunkyard tools notify":                          "",
		"hunkyard tools set command-guard.stashes off":   reason,
		"hunkyard tools set secret-guard.allow .env":     reason,
		"hunkyard tools on review-requests":              reason,
		"hunkyard tools off review-requests":             "",
		"hunkyard tools set review-requests.post on":     reason,
		"hunkyard tools reviews --clear":                 reason,
		"hunkyard tools reviews --json":                  "",
		"hunkyard tools set":                             "",
		"make tools set all":                             "",
		"hunkyard notify --kind done":                    "",
		"hunkyard tools on command-guard":                "",
		"hunkyard tools":                                 "",
		"git commit -m 'Add hunkyard tools allow'":       "",
	})
}

func TestOtherCallsPass(t *testing.T) {
	home := t.TempDir()
	call := bash(t, home, "rm -rf /")
	call.Event = toolhooks.PostToolUse
	if reply, err := Handle(home, call); err != nil || reply.Denied != nil {
		t.Errorf("after the call: %+v, %v", reply, err)
	}
	for _, input := range []string{`{"file_path":"/"}`, `{"command":{"a":1}}`, `[]`, ``} {
		call := toolhooks.Call{Event: toolhooks.PreToolUse, Input: json.RawMessage(input)}
		if reply, err := Handle(home, call); err != nil || reply.Denied != nil {
			t.Errorf("%s: %+v, %v", input, reply, err)
		}
	}
	codex := toolhooks.Call{Host: tools.Codex, Event: toolhooks.PreToolUse, Cwd: home, Input: json.RawMessage(`{"command":["bash","-lc","rm -rf /"]}`)}
	if reply, err := Handle(home, codex); err != nil || reply.Denied == nil {
		t.Errorf("Codex's list of words: %+v, %v", reply, err)
	}
}

func TestLossesTheUserDoesNotWantBlockedPass(t *testing.T) {
	repo, home := shop(t), t.TempDir()
	edit(t, repo, "main.go")
	testutil.Git(t, repo, "stash")
	testutil.Git(t, repo, "checkout", "-q", "-b", "topic")
	edit(t, repo, "notes.md")
	commit(t, repo, "Edit notes")
	testutil.Git(t, repo, "checkout", "-q", "main")
	edit(t, repo, "old.go")
	for option, command := range map[string]string{
		tools.CommandGuardChanges:  "git reset --hard",
		tools.CommandGuardStashes:  "git stash drop",
		tools.CommandGuardBranches: "git branch -D topic",
		tools.CommandGuardFolders:  "rm -rf " + filepath.ToSlash(repo),
	} {
		if reasonFor(t, home, repo, command) == "" {
			t.Errorf("%q is not blocked by default", command)
		}
		if err := tools.SetOption(tools.File(home), option, "off"); err != nil {
			t.Fatal(err)
		}
		if reason := reasonFor(t, home, repo, command); reason != "" {
			t.Errorf("%q with %s off: %s", command, option, reason)
		}
		if err := tools.SetOption(tools.File(home), option, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := tools.SetOption(tools.File(home), tools.CommandGuardStashes, "off"); err != nil {
		t.Fatal(err)
	}
	if reasonFor(t, home, repo, "git stash drop && git reset --hard") == "" {
		t.Error("a command after an unblocked loss is not checked")
	}
}
