package session

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

func TestGeneratedFilesStayMarkedInEveryView(t *testing.T) {
	dir := newBudgetRepo(t, 25, 1)
	writeFile(t, filepath.Join(dir, ".gitattributes"), "*.pb.go linguist-generated\n")
	writeFile(t, filepath.Join(dir, "src", "api.pb.go"), "package p\n")
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-qm", "generated file")
	base, head := gitT(t, dir, "rev-parse", "HEAD~1"), gitT(t, dir, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(dir, "src", "api.pb.go"), "package p\n\nvar changed int\n")

	sess, err := NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sess.ReviewDir = t.TempDir()
	t.Cleanup(sess.QuiesceForTest)
	check := func(view, path string, info SessionInfo) {
		t.Helper()
		for _, f := range info.Files {
			if f.Path == path {
				if !f.Generated {
					t.Errorf("%s: %s is not marked as generated", view, path)
				}
				return
			}
		}
		t.Errorf("%s: %s is missing", view, path)
	}
	const known, added = "src/api.pb.go", "src/added.pb.go"
	check("new review", known, sess.GetSessionInfo())
	check("unstaged scope", known, sess.GetSessionInfoScoped(context.Background(), "unstaged", ""))
	check("one commit", known, sess.GetSessionInfoScoped(context.Background(), "", head))

	if err := sess.SetFocus(Focus{Kind: FocusRange, BaseSHA: base, HeadSHA: head}); err != nil {
		t.Fatal(err)
	}
	check("commit range", known, sess.GetSessionInfo())
	if err := sess.SetFocus(Focus{Kind: FocusWorkingTree}); err != nil {
		t.Fatal(err)
	}
	check("back to the working tree", known, sess.GetSessionInfo())

	writeFile(t, filepath.Join(dir, filepath.FromSlash(added)), "package p\n")
	sess.RefreshFileList()
	check("file found by a round", added, sess.GetSessionInfo())
}
