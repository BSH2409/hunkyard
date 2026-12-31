package main

import (
	"os"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestMain(m *testing.M) {
	// The test binary stands in for hunkyard when a command starts itself again.
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "_notify-send":
			runNotifySend(nil)
			return
		case "_review-requests-worker":
			runReviewRequestsWorker(nil)
			return
		}
	}
	cleanup := testutil.PrependFailingForgeCLIs()
	code := testutil.RunWithTempHome(m)
	cleanup()
	os.Exit(code)
}
