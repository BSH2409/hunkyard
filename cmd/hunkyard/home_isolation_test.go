package main

import (
	"os"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "_notify-send" {
		runNotifySend(nil)
		return
	}
	cleanup := testutil.PrependFailingForgeCLIs()
	code := testutil.RunWithTempHome(m)
	cleanup()
	os.Exit(code)
}
