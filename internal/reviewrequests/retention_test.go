//go:build !windows

package reviewrequests

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

func writeCopy(t *testing.T, home, name string, usedAt time.Time) {
	t.Helper()
	clone := clonePath(home, "example/"+name)
	if err := os.MkdirAll(clone, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clone, "pack"), make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(clone, usedAt, usedAt); err != nil {
		t.Fatal(err)
	}
}

func copiesIn(t *testing.T, home string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(folderIn(home), "clones", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for i, path := range paths {
		paths[i] = filepath.Base(path)
	}
	return paths
}

func TestCopiesHaveALimit(t *testing.T) {
	previous := copiesLimit
	copiesLimit = 2500
	t.Cleanup(func() { copiesLimit = previous })
	home := t.TempDir()
	setNetwork(t, false)
	for name, age := range map[string]int{"unused": 15, "older": 3, "newer": 2, "newest": 1} {
		writeCopy(t, home, name, noon.AddDate(0, 0, -age))
	}
	lock := filepath.Join(home, ".hunkyard", "locks", "review-requests-worker.lock")
	unlock, err := config.TryLockFile(lock)
	if err != nil || unlock == nil {
		t.Fatal(err)
	}
	if err := clean(context.Background(), home, noon); err != nil || len(copiesIn(t, home)) != 4 {
		t.Errorf("during a review: %q, %v", copiesIn(t, home), err)
	}
	unlock()
	if err := clean(context.Background(), home, noon); err != nil {
		t.Fatal(err)
	}
	if left := copiesIn(t, home); !slices.Equal(left, []string{"example__newer.git", "example__newest.git"}) {
		t.Errorf("left %q", left)
	}
}

func TestOldRecordsGoOnlyOnceClosed(t *testing.T) {
	closedAt := map[int]time.Time{1: noon.AddDate(0, 0, -31), 2: noon.AddDate(0, 0, -1), 3: {}}
	var pulls []*fakePull
	for number, at := range closedAt {
		pull := requestedPull(number)
		pull.ClosedAt = at
		pulls = append(pulls, pull)
	}
	startGitHub(t, fakeGitHub{Pulls: pulls})
	home := t.TempDir()
	for number := 1; number <= 4; number++ {
		at := noon.AddDate(0, 0, -40)
		if number == 4 {
			at = noon.AddDate(0, 0, -2)
		}
		if err := (store{home}).update("example/shop", number, func(record *Record) {
			record.add(requestAt(strconv.Itoa(number), "a"), at)
			record.finish("a", at)
			record.Findings, record.PostedReview = []Finding{{Title: "A bug"}}, "A bug"
		}); err != nil {
			t.Fatal(err)
		}
	}
	numbers := func() (left, withText []int) {
		for _, record := range recordsIn(t, home) {
			left = append(left, record.Number)
			if len(record.Findings) > 0 || record.PostedReview != "" {
				withText = append(withText, record.Number)
			}
		}
		return left, withText
	}
	setNetwork(t, false)
	if err := clean(context.Background(), home, noon); err != nil {
		t.Fatal(err)
	}
	if left, withText := numbers(); !slices.Equal(left, []int{1, 2, 3, 4}) || !slices.Equal(withText, []int{4}) {
		t.Errorf("offline: %v left, %v with their text", left, withText)
	}
	setNetwork(t, true)
	if err := clean(context.Background(), home, noon); err != nil {
		t.Fatal(err)
	}
	if left, _ := numbers(); !slices.Equal(left, []int{2, 3, 4}) {
		t.Errorf("online: %v left", left)
	}
}

func TestAPollCleansOnceADay(t *testing.T) {
	startGitHub(t, fakeGitHub{})
	home := switchedOn(t, noon, nil)
	setNetwork(t, false)
	for _, step := range []struct {
		after time.Duration
		left  int
	}{{0, 0}, {time.Hour, 1}, {25 * time.Hour, 0}} {
		writeCopy(t, home, "unused", noon.AddDate(0, 0, -15))
		poll(t, home, noon.Add(step.after))
		if left := len(copiesIn(t, home)); left != step.left {
			t.Errorf("after %s: %d copies", step.after, left)
		}
	}
}

func TestLogsStaySmall(t *testing.T) {
	home := t.TempDir()
	setNetwork(t, false)
	log := LogFile(home)
	if err := os.MkdirAll(filepath.Dir(log), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, make([]byte, logLimit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := clean(context.Background(), home, noon); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(log); err == nil && info.Size() > logLimit {
		t.Errorf("%d bytes", info.Size())
	}
}

func TestClearKeepsTheStart(t *testing.T) {
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{requestedPull(101, fakeEvent{"E1", "hubot", "octocat", noon.Add(-time.Minute)}, fakeEvent{"E2", "hubot", "octocat", noon.Add(time.Minute)})}})
	home := switchedOn(t, noon, nil)
	poll(t, home, noon.Add(2*time.Minute))
	writeCopy(t, home, "shop", noon)
	if err := Clear(home, noon.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(recordsIn(t, home)) != 0 || len(copiesIn(t, home)) != 0 {
		t.Errorf("%+v, %q", recordsIn(t, home), copiesIn(t, home))
	}
	poll(t, home, noon.Add(time.Hour))
	if records := recordsIn(t, home); len(records) != 0 {
		t.Errorf("old requests are back: %+v", records)
	}
}

func TestAResultThatWasNotSentIsKept(t *testing.T) {
	at := time.Now().AddDate(0, 0, -40)
	pull := requestedPull(1)
	pull.ClosedAt = at
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{pull}})
	home := t.TempDir()
	setNetwork(t, true)
	if err := (store{home}).update("example/shop", 1, func(record *Record) {
		record.add(requestAt("1", "a"), at)
		record.finish("a", at)
		record.Unsent = []webhook.Message{{Title: "Done"}}
	}); err != nil {
		t.Fatal(err)
	}
	if err := clean(context.Background(), home, time.Now()); err != nil {
		t.Fatal(err)
	}
	if records := recordsIn(t, home); len(records) != 1 {
		t.Errorf("%d records", len(records))
	}
}
