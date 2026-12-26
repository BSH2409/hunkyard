package preferences

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestShellFileWork(t *testing.T) {
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, "app"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.go", "app/user.rb", "notes.md"} {
		if err := os.WriteFile(filepath.Join(cwd, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		command        string
		named, written []string
	}{
		{command: "cat main.go", named: []string{"main.go"}},
		{command: "sed -n 1,20p app/user.rb | head", named: []string{"app/user.rb"}},
		{command: "cd app && grep -n name *.rb", named: []string{"app/user.rb"}},
		{command: "git diff -- main.go notes.md", named: []string{"main.go", "notes.md"}},
		{command: "cat missing.go"},
		{command: "ls app"},
		{command: "sed -i 's/a/b/' main.go", written: []string{"main.go"}},
		{command: "sed -ni 1p main.go", written: []string{"main.go"}},
		{command: "perl -pi -e 's/a/b/' app/user.rb", written: []string{"app/user.rb"}},
		{command: "cat > new.go <<'E'\npackage main\nE", written: []string{"new.go"}},
		{command: "python3 - <<'E'\np='main.go'; s=open(p).read()\nopen(p,'w').write(s)\nE", written: []string{"main.go"}},
		{command: "python3 - <<'E'\nprint(open('main.go').read())\nE"},
		{command: "cd app && python3 -c \"open('user.rb','w').write('x')\"", written: []string{"app/user.rb"}},
		{command: "python3 - <<'E'\nopen(S + 'try.go','w').write(open(S+'main.go').read())\nE"},
		{command: "cat main.go && sed -i 's/a/b/' notes.md", named: []string{"main.go"}, written: []string{"notes.md"}},
	} {
		work := shellFileWork(tc.command, cwd)
		relative := func(names []string) []string {
			var got []string
			for _, name := range names {
				rel, _ := filepath.Rel(cwd, name)
				got = append(got, filepath.ToSlash(rel))
			}
			return got
		}
		if named, written := relative(work.named), relative(slices.Sorted(maps.Keys(work.written))); !slices.Equal(named, tc.named) || !slices.Equal(written, tc.written) {
			t.Errorf("%q: named %v, written %v; want %v, %v", tc.command, named, written, tc.named, tc.written)
		}
	}
}

func TestScriptTextStartsWhereItNamesTheFile(t *testing.T) {
	work := shellFileWork("python3 - <<'E'\nopen('a.go','w').write('first')\nopen('b.rb','w').write('second')\nE", "/work/shop")
	if a, b := work.written["/work/shop/a.go"], work.written["/work/shop/b.rb"]; !strings.Contains(a, "first") || strings.Contains(b, "first") || !strings.Contains(b, "second") {
		t.Fatalf("a.go %q, b.rb %q", a, b)
	}
}
