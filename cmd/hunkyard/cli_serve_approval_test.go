package main

import (
	"os"
	"testing"

	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

// A daemon that closed itself after an approval applies cleanup_on_approve
// only for an approval with no unresolved comments, and never when another
// daemon has taken the review's key over.
func TestCleanupAfterApprovedClose(t *testing.T) {
	const key = "012345abcdef"
	for _, tc := range []struct {
		name      string
		clean     bool
		takenOver bool
		want      bool
	}{
		{"approval with no unresolved comments", true, false, true},
		{"approval with an open comment", false, false, false},
		{"another daemon took the key over", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			if tc.takenOver {
				if err := daemon.WriteSessionFile(key, daemon.SessionEntry{PID: os.Getpid() + 1, Port: 1, Host: "127.0.0.1"}); err != nil {
					t.Fatal(err)
				}
			}
			var cleaned []string
			previous := cleanupOnApproval
			cleanupOnApproval = func(approved bool, reviewPath string, enabled bool) {
				if approved && enabled {
					cleaned = append(cleaned, reviewPath)
				}
			}
			t.Cleanup(func() { cleanupOnApproval = previous })
			cleanupAfterApprovedClose(key, "/reviews/"+key, tc.clean, true)
			if (len(cleaned) == 1) != tc.want {
				t.Fatalf("cleaned = %v, want cleanup %v", cleaned, tc.want)
			}
		})
	}
}
