package session

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

type (
	DiffLine = vcs.DiffLine
)

var (
	planSessionKey         = PlanSessionKey
	commitAt               = vcs.CommitAtForTest
	newProcessGroup        = daemon.NewProcessGroupForTest
	terminateProcess       = daemon.TerminateProcess
	processExists          = daemon.ProcessExists
	loadSnapshotsFile      = loadSnapshotsFromDisk
	saveSnapshotsFile      = SaveSnapshotsFile
	saveHunkyardJSON       = SaveHunkyardJSON
	LoadHunkyardJSON       = loadHunkyardJSONForTest
	cloneRoundSnapshots    = CloneRoundSnapshots
	resetDefaultBranchOnce = vcs.ResetDefaultBranchOnceForTest
	ParseUnifiedDiff       = vcs.ParseUnifiedDiff
	fileDiffUnified        = vcs.FileDiffUnifiedForTest
)

func loadHunkyardJSONForTest(hunkyardPath string) (HunkyardJSON, error) {
	if err := ensureReviewFolder(hunkyardPath); err != nil {
		return HunkyardJSON{}, err
	}
	return readHunkyardJSONFromDisk(hunkyardPath)
}

var BackgroundCleanupForTest = backgroundCleanup

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	fn()
	w.Close()
	os.Stderr = old
	var buf bytes.Buffer
	io.Copy(&buf, r)
	return buf.String()
}
