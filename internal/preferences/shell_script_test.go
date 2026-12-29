package preferences

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func hereDocumentOf(command, text string) string {
	return command + " <<'EOF'\n" + text + "\nEOF"
}

func TestGitActionsReadWhatTheShellRuns(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	for _, tc := range []struct {
		name, command  string
		verb, dir, msg string
	}{
		{name: "parentheses", command: "(git commit -m a)", verb: "commit", msg: "a"},
		{name: "nested parentheses", command: "( (true) && git push )", verb: "push"},
		{name: "braces", command: "{ git commit -m a; }", verb: "commit", msg: "a"},
		{name: "condition", command: "if git diff --quiet; then git commit -m a; fi", verb: "commit", msg: "a"},
		{name: "negated condition", command: "if ! git push; then echo no; fi", verb: "push"},
		{name: "loop", command: "for r in a b; do git -C $r push; done", verb: "push"},
		{name: "loop that enters a folder", command: "while true; do cd shop && git push; done", verb: "push", dir: "shop"},
		{name: "case", command: "case $x in a) git push;; esac", verb: "push"},
		{name: "substitution", command: "out=$(git push 2>&1)", verb: "push"},
		{name: "quoted substitution", command: `out="$(cd shop && git push 2>&1)"`, verb: "push", dir: "shop"},
		{name: "substitution in backticks", command: "out=`git push`", verb: "push"},
		{name: "comment with a quote before", command: "# don't stop\ngit commit -m a", verb: "commit", msg: "a"},
		{name: "folder left with the parentheses", command: "(cd blog && git diff); git commit -m a", verb: "commit", msg: "a"},
		{name: "folder kept inside them", command: "cd shop; (git commit -m a)", verb: "commit", dir: "shop", msg: "a"},
		{name: "folder for a nested shell", command: "cd shop && bash -c 'git commit -m a'", verb: "commit", dir: "shop", msg: "a"},
		{name: "folder in a variable", command: "W=/work; S=$W/shop; cd $S && git commit -m a", verb: "commit", dir: "/work/shop", msg: "a"},
		{name: "folder in the home", command: "cd ~/shop && git push", verb: "push", dir: filepath.Join(home, "shop")},
		{name: "message in a variable", command: `M="Fix totals"; git commit -m "$M"`, verb: "commit", msg: "Fix totals"},
		{name: "folder entered in steps", command: "cd shop && cd app && git push", verb: "push", dir: "shop/app"},
		{name: "folder only the shell knows", command: "cd shop && cd $(ls | head -1) && git push", verb: "push", dir: "shop"},
		{name: "message only the shell knows", command: `git commit -m "Fix #$n"`, verb: "commit"},
		{name: "message quoting a command", command: "git commit -m 'Run `x`'", verb: "commit", msg: "Run `x`"},
		{name: "message on standard input", command: hereDocumentOf("git commit -F -", "Fix totals"), verb: "commit", msg: "Fix totals"},
		{name: "message in a here-document", command: `git commit -m "$(` + hereDocumentOf("cat", "Don't \"round\" (twice)") + "\n)\"", verb: "commit", msg: "Don't \"round\" (twice)"},

		{name: "text written to a file", command: hereDocumentOf("cat > notes.md", "git commit -m a")},
		{name: "text for another program", command: hereDocumentOf("python3 -", "it's = '''\ngit push\n'''")},
		{name: "text beside a commit", command: hereDocumentOf("cat > notes.md", "git push") + "\ngit commit -m a", verb: "commit", msg: "a"},
		{name: "indented terminator", command: "cat <<-END > notes.md\n\tgit push\n\tEND\ntrue"},
		{name: "document that runs a command", command: "cat > notes.md <<EOF\n$(git push)\nEOF", verb: "push"},
		{name: "document that only names one", command: "cat > notes.md <<EOF\n\\$(git push)\nEOF"},
		{name: "comment", command: "true # (git push)\n# git push"},
		{name: "quoted text", command: `echo "(git push)" '$(git push)' "if x; then git push; fi"`},
		{name: "script that runs itself first", command: hereDocumentOf("cat > run.sh", "sh run.sh; git push") + "\nsh run.sh", verb: "push"},
		{name: "arithmetic", command: "echo $((1 << 2)) $((3 * (4 + 5)))"},

		{name: "document for a shell", command: hereDocumentOf("bash", "git commit -m a"), verb: "commit", msg: "a"},
		{name: "document for a shell in a folder", command: hereDocumentOf("cd shop && sh -s", "git push"), verb: "push", dir: "shop"},
		{name: "document piped to a shell", command: "cat <<'EOF' | bash\ngit push\nEOF", verb: "push"},
		{name: "document for a shell in a container", command: hereDocumentOf("docker exec -i app sh", "git push"), verb: "push"},
		{name: "script written, then run by a shell", command: hereDocumentOf("cat > run.sh", "git push") + "\nbash run.sh", verb: "push"},
		{name: "script written, then run", command: hereDocumentOf("cat > ./run.sh", "git push") + "\nchmod +x ./run.sh && ./run.sh", verb: "push"},
		{name: "script written, then sourced", command: hereDocumentOf("cat > run.sh", "git push") + "\n. run.sh", verb: "push"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := firstGitAction(tc.command)
			if ok != (tc.verb != "") || got.Verb != tc.verb || got.Dir != tc.dir || strings.TrimSpace(got.Message) != tc.msg {
				t.Fatalf("%q\ngot  %q in %q, message %q\nwant %q in %q, message %q", tc.command, got.Verb, got.Dir, got.Message, tc.verb, tc.dir, tc.msg)
			}
		})
	}
}

func TestGuardReadsShellSyntax(t *testing.T) {
	s, _ := guardedStore(t, "commit_message_format", `^Refs #\d+: `)
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "existing.txt"), []byte("wip\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		command string
		blocked bool
	}{
		"parentheses":                  {"(git commit -m wip)", true},
		"condition":                    {"if true; then git commit -m wip; fi", true},
		"text":                         {hereDocumentOf("cat > notes.md", "git commit -m wip"), false},
		"matching":                     {"(git commit -m 'Refs #1: Fix totals')", false},
		"unknown message":              {`git commit -m "Refs #$n: Fix totals"`, false},
		"message written to a file":    {hereDocumentOf("cat > msg.txt", "wip") + "\ngit commit -F msg.txt", true},
		"message on standard input":    {hereDocumentOf("git commit --file=-", "wip"), true},
		"message in an existing file":  {"git commit -aF existing.txt", true},
		"matching message in a file":   {hereDocumentOf("cat > msg.txt", "Refs #1: Fix totals") + "\ngit commit -F msg.txt", false},
		"message file nobody can read": {"git commit -F missing.txt", false},
	} {
		if blocked, reason := denied(preToolUse(t, s, "s1", folder, tc.command)); blocked != tc.blocked {
			t.Errorf("%s: %q blocked = %v %q", name, tc.command, blocked, reason)
		}
	}
}

func TestAgentCannotHideAnOverrideInShellSyntax(t *testing.T) {
	const override = "hunkyard preferences allow rule_1 --once"
	for name, command := range map[string]string{
		"parentheses":          "(" + override + ")",
		"condition":            "if true; then " + override + "; fi",
		"substitution":         `echo "$(` + override + `)"`,
		"document for a shell": hereDocumentOf("bash", override),
		"script run":           hereDocumentOf("cat > /tmp/x.sh", override) + "\nsh /tmp/x.sh",
		"command in variables": "P=preferences; hunkyard $P allow rule_1 --once",
	} {
		if !runsPreferenceOverride(command) {
			t.Errorf("%s: %q was let through", name, command)
		}
	}
	if command := hereDocumentOf("cat > notes.md", override); runsPreferenceOverride(command) {
		t.Errorf("text about an override was refused: %q", command)
	}
}

func TestAgentCannotAllowACallTheToolsBlocked(t *testing.T) {
	s := testStore(t)
	for command, want := range map[string]bool{
		"/opt/hunkyard tools --json allow abc": true,
		"hunkyard tools off secret-guard":      true,
		"hunkyard tools on copy":               false,
	} {
		if blocked, reason := denied(preToolUse(t, s, "s1", t.TempDir(), command)); blocked != want || blocked && !strings.Contains(reason, "Only the user can") {
			t.Errorf("%q blocked = %v %q", command, blocked, reason)
		}
	}
}

func TestGuardSeesPathsStagedInShellSyntax(t *testing.T) {
	repo := guardRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "app"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "app", "draft-plan.md"), []byte("plan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		command string
		want    int
	}{
		"parentheses":         {"(git add .)", 1},
		"after a cd":          {"cd app && git add .", 1},
		"text":                {hereDocumentOf("cat > notes", "git add ."), 0},
		"left the folder":     {"(cd /) && git add app", 1},
		"folder with nothing": {"cd / && git add .", 0},
	} {
		command := "(" + tc.command + "\n)\ngit commit -m a"
		got := pathsToCommit(gitActions(command)[0], command, repo, repo)
		if len(got) != tc.want || tc.want == 1 && got[0] != "app/draft-plan.md" {
			t.Errorf("%s: staged %v, want %d", name, got, tc.want)
		}
	}
}
