package preferences

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEditedPathsClaudeAndCodex(t *testing.T) {
	if got := editedPaths("Edit", map[string]any{"file_path": "/repo/app/models/user.rb"}); !slices.Equal(got, []string{"/repo/app/models/user.rb"}) {
		t.Fatalf("claude edit: %v", got)
	}
	patch := "*** Begin Patch\n*** Update File: app/jobs/sync_job.rb\n@@\n-a\n+b\n*** Add File: spec/jobs/sync_job_spec.rb\n+it\n*** End Patch"
	if got := editedPaths("apply_patch", map[string]any{"command": []any{"apply_patch", patch}}); !slices.Equal(got, []string{"app/jobs/sync_job.rb", "spec/jobs/sync_job_spec.rb"}) {
		t.Fatalf("codex patch: %v", got)
	}
	if got := editedPaths("Read", map[string]any{"file_path": "/repo/a.rb"}); got != nil {
		t.Fatalf("read tool treated as an edit: %v", got)
	}
}

func TestPathSurfaces(t *testing.T) {
	got := pathSurfacesFor([]string{"app/jobs/sync_job.rb", "db/migrate/1_add.rb"}, "")
	for _, want := range []string{"ruby", "rails", "jobs", "database"} {
		if !slices.Contains(got, want) {
			t.Fatalf("surfaces %v missing %s", got, want)
		}
	}
}

func editContext(t *testing.T, s *Store, tool string, input map[string]any) map[string]any {
	t.Helper()
	return hookResponse(t, s, "PreToolUse", map[string]any{"session_id": "s1", "cwd": t.TempDir(), "tool_name": tool, "tool_input": input})
}

func TestEditInjectsRubyRulesOnce(t *testing.T) {
	s := testStore(t)
	captureRule(t, s, "Write Ruby method definitions over multiple lines.", "ruby")
	captureRule(t, s, "Prefer CSS variables for colours.", "frontend")
	first := editContext(t, s, "Edit", map[string]any{"file_path": "/repo/app/models/user.rb"})
	output := record(first["hookSpecificOutput"])
	context := textField(output["additionalContext"])
	if !strings.Contains(context, "multiple lines") || strings.Contains(context, "CSS variables") || output["permissionDecision"] != nil {
		t.Fatalf("edit context: %v", first)
	}
	second := editContext(t, s, "Write", map[string]any{"file_path": "/repo/app/models/account.rb"})
	if second["hookSpecificOutput"] != nil {
		t.Fatalf("same rules injected twice: %v", second)
	}
}

func TestEditUnknownToolPasses(t *testing.T) {
	s := testStore(t)
	captureRule(t, s, "Write Ruby method definitions over multiple lines.", "ruby")
	if response := editContext(t, s, "Glob", map[string]any{"pattern": "**/*.rb"}); response["hookSpecificOutput"] != nil {
		t.Fatalf("non-edit tool got context: %v", response)
	}
}

func TestEditRulesReloadAfterEpoch(t *testing.T) {
	for _, tc := range []struct {
		mode        string
		wantReload  bool
		description string
	}{
		{mode: "ranked", wantReload: true, description: "a new context has lost the rule"},
		{mode: "classic", description: "classic injects a rule once per session"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", tc.mode)
			s := testStore(t)
			captureRule(t, s, "Write Ruby method definitions over multiple lines.", "ruby")
			edit := func() bool {
				response := editContext(t, s, "Edit", map[string]any{"file_path": "/repo/app/models/user.rb"})
				return strings.Contains(textField(record(response["hookSpecificOutput"])["additionalContext"]), "multiple lines")
			}
			if !edit() {
				t.Fatal("first edit must inject the rule")
			}
			if edit() {
				t.Fatal("second edit must not inject it again")
			}
			if via := s.loadSession("s1").Exposures[textField(storedRule(t, s, "multiple lines")["id"])].Via; via != "edit" {
				t.Fatalf("exposure via = %q", via)
			}
			if err := s.updateSession("s1", func(state *sessionState) { state.startEpoch("2026-08-19T12:00:00Z") }); err != nil {
				t.Fatal(err)
			}
			if got := edit(); got != tc.wantReload {
				t.Fatalf("reload after epoch = %v, want %v: %s", got, tc.wantReload, tc.description)
			}
		})
	}
}

func TestPathSurfacesUseRepositoryRelativePaths(t *testing.T) {
	cwd := "/home/me/test/shop"
	got := pathSurfacesFor([]string{"/home/me/test/shop/app/models/user.rb"}, cwd)
	for _, unwanted := range []string{"testing"} {
		for _, surface := range got {
			if surface == unwanted {
				t.Fatalf("parent directory chose surface %q: %v", unwanted, got)
			}
		}
	}
}

func TestEditRulesFollowTheRepositoryOfTheFile(t *testing.T) {
	repo, elsewhere := guardRepo(t), t.TempDir()
	stage(t, repo, "web/main.rb")
	for _, args := range [][]string{
		{"commit", "-qm", "init"},
		{"worktree", "add", "-q", "--detach", filepath.Join(repo, ".worktrees", "inner")},
		{"worktree", "add", "-q", "--detach", filepath.Join(elsewhere, "linked")},
		{"init", "-q", filepath.Join(repo, "vendor", "nested")},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	link := filepath.Join(elsewhere, "link")
	for target, name := range map[string]string{filepath.Join(repo, "web"): link, elsewhere: filepath.Join(repo, "shared")} {
		if err := os.Symlink(target, name); err != nil {
			t.Skipf("symlink: %v", err)
		}
	}
	web := filepath.Join(repo, "web")
	for _, tc := range []struct {
		description, cwd, file, name string
		delivered                    bool
	}{
		{"a file beside the current folder", web, filepath.Join(repo, "lib", "new", "x.rb"), "lib/new/x.rb", true},
		{"a file in the current folder", web, filepath.Join(web, "x.rb"), "web/x.rb", true},
		{"a relative path", web, "x.rb", "web/x.rb", true},
		{"a relative path that leaves the current folder", web, "../lib/x.rb", "lib/x.rb", true},
		{"a linked worktree inside the repository", repo, filepath.Join(repo, ".worktrees", "inner", "lib", "x.rb"), "lib/x.rb", true},
		{"a linked worktree elsewhere", web, filepath.Join(elsewhere, "linked", "lib", "x.rb"), "lib/x.rb", true},
		{"a current folder reached through a symlink", link, filepath.Join(repo, "lib", "x.rb"), "lib/x.rb", true},
		{"a file reached through a symlink", web, filepath.Join(link, "x.rb"), "web/x.rb", true},
		{"a file outside the repository", web, filepath.Join(elsewhere, "x.rb"), "", false},
		{"a file a symlink takes outside the repository", web, filepath.Join(repo, "shared", "x.rb"), "", false},
		{"a repository nested in this one", repo, filepath.Join(repo, "vendor", "nested", "x.rb"), "", false},
	} {
		s := testStore(t)
		key, err := RepositoryKey(tc.cwd)
		if err != nil {
			t.Fatal(err)
		}
		directive := "Write Ruby method definitions over multiple lines."
		if _, err := s.Capture(CaptureInput{Feedback: directive, Directive: directive, Scope: "repository", RepoKey: key, Surfaces: []string{"ruby"}, Explicit: true, Source: "cli", SessionID: "seed", TurnID: "seed"}); err != nil {
			t.Fatal(err)
		}
		response := hookResponse(t, s, "PreToolUse", map[string]any{"session_id": "s1", "cwd": tc.cwd, "tool_name": "Edit", "tool_input": map[string]any{"file_path": tc.file}})
		if got := strings.Contains(textField(record(response["hookSpecificOutput"])["additionalContext"]), directive); got != tc.delivered {
			t.Errorf("%s: rule delivered = %v, want %v", tc.description, got, tc.delivered)
		}
		if file := editedFileFor(tc.file, tc.cwd); file.inside != tc.delivered || tc.delivered && file.name != tc.name {
			t.Errorf("%s: %+v, want name %q", tc.description, file, tc.name)
		}
	}
}
