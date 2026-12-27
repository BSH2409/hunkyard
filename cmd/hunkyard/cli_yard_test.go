package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/yardtui"
)

func TestYardReview(t *testing.T) {
	entry := session.InboxEntry{
		Key: "aaaaaaaaaaaa", Label: "main", Repository: "shop", Cwd: "/work/shop", Branch: "main",
		State: "waiting_for_reviewer", Round: 2, Unresolved: 3, URL: "http://localhost:3001", LastActivity: "2026-12-25T10:00:00Z",
	}
	want := yardtui.Review{
		Key: "aaaaaaaaaaaa", Title: "main", Repository: "shop", Folder: "/work/shop", Branch: "main",
		State: yardtui.ReviewWaiting, Round: 2, OpenComments: 3, URL: "http://localhost:3001",
		LastActivity: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
	}
	if got := yardReview(entry); !reflect.DeepEqual(got, want) {
		t.Fatalf("review = %+v, want %+v", got, want)
	}
}

func TestYardReviewTitle(t *testing.T) {
	testutil.SetHome(t, "/home/me")
	for _, tc := range []struct{ name, label, want string }{
		{"branch", "feat/login", "feat/login"},
		{"range", "range:36bd61f8e4f633abe4180cacc5185b77f1a89b95..79046ebf2606c626def8a34282a57c11cc8bc530", "36bd61f8..79046ebf"},
		{"range of some files", "range:36bd61f8e4f633abe4180cacc5185b77f1a89b95..79046ebf2606c626def8a34282a57c11cc8bc530 src", "36bd61f8..79046ebf src"},
		{"plan", "/home/me/.hunkyard/plans/checkout/current.md", "plan checkout"},
		{"plan of an agent", "/home/me/.hunkyard/plans/0f3a/checkout/current.md", "plan checkout"},
		{"file under home", "/home/me/notes/today.md", "~/notes/today.md"},
		{"preview in the folder", "preview /home/me/shop/page.html", "preview page.html"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := yardReview(session.InboxEntry{Label: tc.label, Cwd: "/home/me/shop"}).Title; got != tc.want {
				t.Fatalf("title = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOpenReportsAReviewThatEndedAfterItWasListed(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	if err := os.WriteFile(filepath.Join(home, ".hunkyard.config.json"), []byte(`{"open_cmd":"true"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	listed := yardtui.Review{Key: "aaaaaaaaaaaa", State: yardtui.ReviewWaiting, URL: "http://localhost:3001"}
	if url, err := (machineReviews{}).Open(listed); err == nil {
		t.Fatalf("opened %s, where nothing answers", url)
	}
}

func TestOpenedWithin(t *testing.T) {
	failure := errors.New("no opener")
	if err := openedWithin(time.Minute, func() error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("err = %v, want the opener's", err)
	}
	release := make(chan struct{})
	defer close(release)
	if err := openedWithin(time.Millisecond, func() error { <-release; return failure }); err != nil {
		t.Fatalf("err = %v for a browser that keeps running, want none", err)
	}
}
