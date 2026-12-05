package preferences

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteIdentity(t *testing.T) {
	alias := func(host string) string {
		if host == "github-work" {
			return "github.com"
		}
		return host
	}
	cases := map[string]string{
		"git@github.com:acme/api.git":           "github.com/acme/api",
		"git@github-work:acme/api.git":          "github.com/acme/api",
		"https://github.com/Acme/api":           "github.com/Acme/api",
		"https://user@GitHub.com/acme/api.git/": "github.com/acme/api",
		"ssh://git@github-work/acme/api.git":    "github.com/acme/api",
		"/srv/git/api.git":                      "",
		"":                                      "",
		"https://github.com/acme":               "",
	}
	for remote, want := range cases {
		if got := remoteIdentity(remote, alias); got != want {
			t.Errorf("remoteIdentity(%q) = %q, want %q", remote, got, want)
		}
	}
}

func TestPackReachCovers(t *testing.T) {
	work := t.TempDir()
	inside := workingPlace{dir: filepath.Join(work, "api"), remote: "github.com/acme/api"}
	sibling := workingPlace{dir: work + "shop", remote: "github.com/someone/shop"}
	cases := []struct {
		reach packReach
		place workingPlace
		want  bool
	}{
		{packReach{PathPrefix: work}, inside, true},
		{packReach{PathPrefix: work}, sibling, false},
		{packReach{Remote: "github.com/acme/*"}, inside, true},
		{packReach{Remote: "github.com/ACME/*"}, inside, true},
		{packReach{Remote: "github.com/acme/*"}, sibling, false},
		{packReach{Remote: "*/*/*"}, workingPlace{dir: work}, false},
	}
	for _, c := range cases {
		if got := c.reach.covers(c.place); got != c.want {
			t.Errorf("%+v covers %+v = %v, want %v", c.reach, c.place, got, c.want)
		}
	}
	for _, bad := range []packReach{{}, {PathPrefix: "relative"}, {PathPrefix: "/a", Remote: "h/o/n"}, {Remote: "github.com/acme"}, {Remote: "h/o/[n"}} {
		if bad.validate() == nil {
			t.Errorf("reach %+v accepted", bad)
		}
	}
}

func TestPackWithAReachLoadsOnlyThere(t *testing.T) {
	// Prompt-time pack rules are pushed here so the prompt shows them.
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "push")
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "acme", map[string]string{
		"core": "---\nsurface: conduct\ntier: core\n---\n- [ticket-in-branch] Name each branch after its ticket.\n",
		"api":  "---\nsurface: api\ntier: prompt\n---\n- [envelope] Wrap every response in the acme envelope.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	work, elsewhere := filepath.Join(t.TempDir(), "work"), t.TempDir()
	repo := filepath.Join(work, "api")
	for _, d := range []string{repo, elsewhere} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("git", "-C", d, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
	}
	if _, err := s.setPackReach("shared-acme", []packReach{{PathPrefix: work}}); err != nil {
		t.Fatal(err)
	}
	texts := func(cwd string) string {
		current, err := s.loadCurrent()
		if err != nil {
			t.Fatal(err)
		}
		_, prompt, err := s.promptPick("add an api endpoint", "", cwd, selectionOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return selectCore(s.reachableRules(current.Rules.rules, cwd), "").Text + prompt.Text
	}
	if text := texts(repo); !strings.Contains(text, "ticket") || !strings.Contains(text, "envelope") {
		t.Fatalf("inside the reach: %q", text)
	}
	if text := texts(elsewhere); strings.Contains(text, "ticket") || strings.Contains(text, "envelope") {
		t.Fatalf("outside the reach: %q", text)
	}
	if _, err := s.setPackReach("shared-acme", nil); err != nil {
		t.Fatal(err)
	}
	if text := texts(elsewhere); !strings.Contains(text, "envelope") {
		t.Fatalf("after --everywhere: %q", text)
	}
	if _, err := s.setPackReach("shared-missing", nil); err == nil {
		t.Fatal("reach set on a pack that is not installed")
	}
}
