package comment

import (
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/session"
)

func withDaemonFocus(t *testing.T, f *session.Focus) {
	t.Helper()
	restore := session.SetProbeDaemonFocusFnForTest(func() *session.Focus {
		if f == nil {
			return nil
		}
		out := *f
		return &out
	})
	t.Cleanup(restore)
}

func writeReviewFileWithScope(t *testing.T, dir, scope string) {
	t.Helper()
	// Use ResolveReviewPath so the fixture key matches production path
	// resolution (including a live daemon session key for this cwd).
	hunkyardPath, err := review.ResolveReviewPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	cj := HunkyardJSON{ActiveDiffScope: scope, Files: map[string]session.HunkyardJSONFile{}}
	if err := review.SaveHunkyardJSON(hunkyardPath, cj); err != nil {
		t.Fatal(err)
	}
}

func TestLoadHunkyardJSONForOutputDir(t *testing.T) {
	outputDir := t.TempDir()
	writeReviewFileWithScope(t, outputDir, "layer")

	hunkyardPath, err := review.ResolveReviewPath(outputDir)
	if err != nil {
		t.Fatal(err)
	}
	cj, ok := loadHunkyardJSONForPath(hunkyardPath)
	if !ok || cj.ActiveDiffScope != "layer" {
		t.Fatalf("review = %+v, ok = %v; want layer scope", cj, ok)
	}
}

func TestResolveCommentScope(t *testing.T) {
	cases := []struct {
		name        string
		override    CommentFocusOverride
		daemonFocus *session.Focus
		diskScope   string
		wantHead    string
		wantScope   string
		wantErr     string
	}{
		{
			name:      "no override, no daemon, no disk scope -> empty",
			override:  ScopeOverrideUnset,
			wantHead:  "",
			wantScope: "",
		},
		{
			name:        "no override, daemon in layer -> inherits both",
			override:    ScopeOverrideUnset,
			daemonFocus: &session.Focus{Kind: session.FocusRange, HeadSHA: "abc123", DiffScope: session.DiffScopeLayer},
			wantHead:    "abc123",
			wantScope:   "layer",
		},
		{
			name:        "no override, daemon in full-stack -> inherits both",
			override:    ScopeOverrideUnset,
			daemonFocus: &session.Focus{Kind: session.FocusRange, HeadSHA: "def456", DiffScope: session.DiffScopeFullStack},
			wantHead:    "def456",
			wantScope:   "full_stack",
		},
		{
			name:      "no override, no daemon, disk says layer -> uses disk, no head",
			override:  ScopeOverrideUnset,
			diskScope: "layer",
			wantHead:  "",
			wantScope: "layer",
		},
		{
			name:        "override=working-tree, daemon in range -> empty (override wins)",
			override:    ScopeOverrideWorkingTree,
			daemonFocus: &session.Focus{Kind: session.FocusRange, HeadSHA: "abc", DiffScope: session.DiffScopeLayer},
			wantHead:    "",
			wantScope:   "",
		},
		{
			name:     "override=full-stack, no active full-stack -> error",
			override: ScopeOverrideFullStack,
			wantErr:  "no active full-stack focus",
		},
		{
			name:        "override=full-stack matches daemon -> uses daemon head",
			override:    ScopeOverrideFullStack,
			daemonFocus: &session.Focus{Kind: session.FocusRange, HeadSHA: "fs1", DiffScope: session.DiffScopeFullStack},
			wantHead:    "fs1",
			wantScope:   "full_stack",
		},
		{
			name:        "override=layer, daemon in full-stack -> error (mismatch)",
			override:    ScopeOverrideLayer,
			daemonFocus: &session.Focus{Kind: session.FocusRange, HeadSHA: "x", DiffScope: session.DiffScopeFullStack},
			wantErr:     "no active layer focus",
		},
		{
			name:      "override=layer, no daemon, disk says layer -> uses disk",
			override:  ScopeOverrideLayer,
			diskScope: "layer",
			wantHead:  "",
			wantScope: "layer",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outputDir := t.TempDir()
			if tc.diskScope != "" {
				writeReviewFileWithScope(t, outputDir, tc.diskScope)
			}
			withDaemonFocus(t, tc.daemonFocus)

			hunkyardPath, err := review.ResolveReviewPath(outputDir)
			if err != nil {
				t.Fatal(err)
			}
			got, err := resolveCommentScopeAtPath(tc.override, hunkyardPath)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err=%v want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.HeadSHA != tc.wantHead || got.DiffScope != tc.wantScope {
				t.Errorf("got=%+v want head=%q scope=%q", got, tc.wantHead, tc.wantScope)
			}
		})
	}
}

func TestResolveCommentScopeCopiesChangeIdentity(t *testing.T) {
	dir := t.TempDir()
	withDaemonFocus(t, &session.Focus{
		Kind: session.FocusRange, Forge: "github", ChangeNumber: 17,
		HeadSHA: "head", BaseSHA: "base", DiffScope: session.DiffScopeLayer,
	})

	hunkyardPath, err := review.ResolveReviewPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := resolveCommentScopeAtPath(ScopeOverrideUnset, hunkyardPath)
	if err != nil {
		t.Fatal(err)
	}
	if scope.Forge != "github" || scope.ChangeNumber != 17 {
		t.Fatalf("change identity = (%q, %d), want (github, 17)", scope.Forge, scope.ChangeNumber)
	}
}

func TestRunComment_StampsScopeFromDaemon_LineLevel(t *testing.T) {
	dir := t.TempDir()
	withDaemonFocus(t, &session.Focus{Kind: session.FocusRange, HeadSHA: "head1", DiffScope: session.DiffScopeLayer})

	hunkyardPath, err := review.ResolveReviewPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := resolveCommentScopeAtPath(ScopeOverrideUnset, hunkyardPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := addCommentToHunkyardJSONScoped("foo.go", 42, 42, "needs review", "tester", dir, scope); err != nil {
		t.Fatal(err)
	}

	cj, err := loadHunkyardJSON(hunkyardPath)
	if err != nil {
		t.Fatal(err)
	}
	cf := cj.Files["foo.go"]
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(cf.Comments))
	}
	c := cf.Comments[0]
	if c.HeadSHA != "head1" || c.DiffScope != "layer" {
		t.Errorf("comment not stamped: %+v", c)
	}
}

func TestRunComment_NoStampWithoutDaemonAndDisk(t *testing.T) {
	dir := t.TempDir()
	withDaemonFocus(t, nil)

	hunkyardPath, err := review.ResolveReviewPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := resolveCommentScopeAtPath(ScopeOverrideUnset, hunkyardPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := addCommentToHunkyardJSONScoped("foo.go", 1, 1, "x", "tester", dir, scope); err != nil {
		t.Fatal(err)
	}

	cj, _ := loadHunkyardJSON(hunkyardPath)
	cf := cj.Files["foo.go"]
	if cf.Comments[0].HeadSHA != "" || cf.Comments[0].DiffScope != "" {
		t.Errorf("expected no stamping in working-tree mode, got %+v", cf.Comments[0])
	}
}
