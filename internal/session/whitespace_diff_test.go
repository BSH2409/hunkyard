package session

import (
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

func TestWhitespaceIgnoredHunks_ShortCircuits(t *testing.T) {
	sentinel := []vcs.DiffHunk{{Header: "@@ sentinel @@"}}

	tests := []struct {
		name           string
		status         string
		ignoreWS       bool
		vc             vcs.VCS
		wantCachedBack bool
	}{
		{name: "flag off", status: "modified", ignoreWS: false, vc: &vcs.GitVCS{}, wantCachedBack: true},
		{name: "added file", status: "added", ignoreWS: true, vc: &vcs.GitVCS{}, wantCachedBack: true},
		{name: "untracked file", status: "untracked", ignoreWS: true, vc: &vcs.GitVCS{}, wantCachedBack: true},
		{name: "deleted file", status: "deleted", ignoreWS: true, vc: &vcs.GitVCS{}, wantCachedBack: true},
		{name: "no vcs", status: "modified", ignoreWS: true, vc: nil, wantCachedBack: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := whitespaceIgnoredHunks(sentinel, tt.status, "", tt.ignoreWS, "code.go", "HEAD", t.TempDir(), tt.vc, Focus{})
			cachedBack := len(got) == 1 && got[0].Header == sentinel[0].Header
			if cachedBack != tt.wantCachedBack {
				t.Errorf("got %v (cachedBack=%v), want cachedBack=%v", got, cachedBack, tt.wantCachedBack)
			}
		})
	}

	t.Run("modified recomputes and collapses", func(t *testing.T) {
		dir := initTestRepo(t)
		writeFile(t, filepath.Join(dir, "code.go"), "func main() {\nreturn\n}\n")
		gitT(t, dir, "add", "code.go")
		gitT(t, dir, "commit", "-m", "add code.go")
		writeFile(t, filepath.Join(dir, "code.go"), "func main() {\n\treturn\n}\n")

		got := whitespaceIgnoredHunks(sentinel, "modified", "", true, "code.go", "HEAD", dir, &vcs.GitVCS{}, Focus{})
		if len(got) != 0 {
			t.Errorf("recompute: got %d hunks, want 0 (whitespace-only change collapses)", len(got))
		}
	})
}

func TestGetFileDiffSnapshot_RangeIgnoreWhitespaceUsesRangeSHAs(t *testing.T) {
	dir := initTestRepo(t)
	writeFile(t, filepath.Join(dir, "code.go"), "func main() {\nreturn 1\n}\n")
	writeFile(t, filepath.Join(dir, "ws.go"), "func main() {\nreturn\n}\n")
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "base")
	base := gitT(t, dir, "rev-parse", "HEAD")

	writeFile(t, filepath.Join(dir, "code.go"), "func main() {\nreturn 2\n}\n")
	writeFile(t, filepath.Join(dir, "ws.go"), "func main() {\n\treturn\n}\n")
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "head")
	head := gitT(t, dir, "rev-parse", "HEAD")

	s := &Session{Mode: "git", RepoRoot: dir, OutputDir: dir, VCS: &vcs.GitVCS{}}
	if err := s.SetFocus(Focus{Kind: FocusRange, BaseSHA: base, HeadSHA: head, DiffScope: DiffScopeLayer}); err != nil {
		t.Fatal(err)
	}

	raw, ok := s.GetFileDiffSnapshot("code.go", false)
	if !ok {
		t.Fatal("GetFileDiffSnapshot(code.go, false) failed")
	}
	if len(raw["hunks"].([]vcs.DiffHunk)) == 0 {
		t.Fatal("expected raw range hunks for code.go")
	}
	ignored, ok := s.GetFileDiffSnapshot("code.go", true)
	if !ok {
		t.Fatal("GetFileDiffSnapshot(code.go, true) failed")
	}
	if len(ignored["hunks"].([]vcs.DiffHunk)) == 0 {
		t.Error("w=1 in range focus returned 0 hunks for a non-whitespace change (used working tree instead of range SHAs)")
	}

	rawWS, ok := s.GetFileDiffSnapshot("ws.go", false)
	if !ok {
		t.Fatal("GetFileDiffSnapshot(ws.go, false) failed")
	}
	if len(rawWS["hunks"].([]vcs.DiffHunk)) == 0 {
		t.Fatal("expected raw range hunks for ws.go")
	}
	ignoredWS, ok := s.GetFileDiffSnapshot("ws.go", true)
	if !ok {
		t.Fatal("GetFileDiffSnapshot(ws.go, true) failed")
	}
	if len(ignoredWS["hunks"].([]vcs.DiffHunk)) != 0 {
		t.Errorf("w=1 in range focus: got %d hunks for a whitespace-only change, want 0", len(ignoredWS["hunks"].([]vcs.DiffHunk)))
	}
}

func TestWhitespaceIgnoredHunks_RangeFallbacks(t *testing.T) {
	sentinel := []vcs.DiffHunk{{Header: "@@ sentinel @@"}}
	dir := initTestRepo(t)

	tests := []struct {
		name  string
		vc    vcs.VCS
		focus Focus
	}{
		{name: "nil vcs", vc: nil, focus: Focus{Kind: FocusRange, BaseSHA: "b", HeadSHA: "h"}},
		{name: "empty SHAs", vc: &vcs.GitVCS{}, focus: Focus{Kind: FocusRange}},
		{name: "bad SHAs", vc: &vcs.GitVCS{}, focus: Focus{Kind: FocusRange, BaseSHA: "deadbeef", HeadSHA: "beefdead"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := whitespaceIgnoredHunks(sentinel, "modified", "", true, "code.go", "HEAD", dir, tt.vc, tt.focus)
			if len(got) != 1 || got[0].Header != sentinel[0].Header {
				t.Errorf("got %v, want cached sentinel back", got)
			}
		})
	}
}

func TestGetFileDiffSnapshot_RangeFullStackUsesDefaultSHA(t *testing.T) {
	dir := initTestRepo(t)
	writeFile(t, filepath.Join(dir, "code.go"), "func main() {\nreturn 1\n}\n")
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "base")
	base := gitT(t, dir, "rev-parse", "HEAD")

	writeFile(t, filepath.Join(dir, "code.go"), "func main() {\nreturn 2\n}\n")
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "default")
	def := gitT(t, dir, "rev-parse", "HEAD")

	writeFile(t, filepath.Join(dir, "code.go"), "func main() {\n\treturn 2\n}\n")
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "head")
	head := gitT(t, dir, "rev-parse", "HEAD")

	s := &Session{Mode: "git", RepoRoot: dir, OutputDir: dir, VCS: &vcs.GitVCS{}}
	if err := s.SetFocus(Focus{Kind: FocusRange, BaseSHA: base, HeadSHA: head, DiffScope: DiffScopeLayer}); err != nil {
		t.Fatal(err)
	}
	layer, ok := s.GetFileDiffSnapshot("code.go", true)
	if !ok {
		t.Fatal("GetFileDiffSnapshot(code.go, true) failed in layer scope")
	}
	if len(layer["hunks"].([]vcs.DiffHunk)) == 0 {
		t.Error("layer w=1: got 0 hunks, want the base..head change")
	}

	if err := s.SetFocus(Focus{Kind: FocusRange, BaseSHA: base, HeadSHA: head, DefaultSHA: def, DiffScope: DiffScopeFullStack}); err != nil {
		t.Fatal(err)
	}
	raw, ok := s.GetFileDiffSnapshot("code.go", false)
	if !ok {
		t.Fatal("GetFileDiffSnapshot(code.go, false) failed in full-stack scope")
	}
	if len(raw["hunks"].([]vcs.DiffHunk)) == 0 {
		t.Fatal("full-stack raw: got 0 hunks, want the whitespace-only change")
	}
	stack, ok := s.GetFileDiffSnapshot("code.go", true)
	if !ok {
		t.Fatal("GetFileDiffSnapshot(code.go, true) failed in full-stack scope")
	}
	if len(stack["hunks"].([]vcs.DiffHunk)) != 0 {
		t.Errorf("full-stack w=1: got %d hunks, want 0 (used base SHA instead of default)", len(stack["hunks"].([]vcs.DiffHunk)))
	}
}
