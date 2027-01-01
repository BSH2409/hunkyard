//go:build !windows

package reviewrequests

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func requestAt(id, head string) Request {
	return Request{ID: id, Kind: Requested, Repository: "example/shop", Number: 101, Title: "Add delivery transport", Head: head, Account: "octocat", By: "hubot", At: noon}
}

func TestTwentyRequestsGiveOneRun(t *testing.T) {
	var record Record
	for i := range 20 {
		record.add(requestAt(fmt.Sprintf("E%d", i), "a"), noon)
	}
	if record.State != Queued || len(record.Waiting) != 20 {
		t.Fatalf("%+v", record)
	}
	record.start()
	record.finish("a", noon)
	if record.State != Idle || len(record.Waiting) != 0 {
		t.Errorf("%+v", record)
	}
}

func TestARequestSeenTwiceCountsOnce(t *testing.T) {
	var record Record
	record.add(requestAt("E1", "a"), noon)
	record.add(requestAt("E1", "a"), noon)
	if len(record.Waiting) != 1 {
		t.Errorf("%d waiting", len(record.Waiting))
	}
	record.start()
	record.finish("a", noon)
	record.add(requestAt("E1", "b"), noon)
	if record.State != Idle {
		t.Errorf("a request already answered is %s", record.State)
	}
}

func TestRequestsDuringARunGiveOneMoreOnlyForNewCommits(t *testing.T) {
	for head, want := range map[string]State{"a": Idle, "b": Queued} {
		var record Record
		record.add(requestAt("E1", "a"), noon)
		record.start()
		for i := range 3 {
			record.add(requestAt(fmt.Sprintf("F%d", i), head), noon)
		}
		if record.State != Running || len(record.Waiting) != 1 {
			t.Fatalf("while running: %+v", record)
		}
		record.finish("a", noon)
		if record.State != want || record.State != Idle && record.Head == record.HandledHead {
			t.Errorf("new head %s: %+v", head, record)
		}
	}
}

func TestNothingChangedIsToldOncePerCommit(t *testing.T) {
	var record Record
	record.add(requestAt("E1", "a"), noon)
	record.start()
	record.finish("a", noon)
	record.add(requestAt("E2", "a"), noon)
	if record.State != Queued || record.Head != record.HandledHead {
		t.Fatalf("asked again: %+v", record)
	}
	record.start()
	record.finish("a", noon)
	record.add(requestAt("E3", "a"), noon)
	if record.State != Idle {
		t.Errorf("asked a third time: %+v", record)
	}
	record.add(requestAt("E4", "b"), noon)
	if record.State != Queued || record.Head == record.HandledHead {
		t.Errorf("new commits: %+v", record)
	}
}

func TestAFailedRunKeepsItsRequests(t *testing.T) {
	var record Record
	record.add(requestAt("E1", "a"), noon)
	record.start()
	record.add(requestAt("E2", "b"), noon)
	record.retry(noon.Add(30 * time.Minute))
	if record.State != Queued || len(record.Waiting) != 2 || !record.NotBefore.Equal(noon.Add(30*time.Minute)) {
		t.Errorf("%+v", record)
	}
}

func TestDueRecordsComeOldestFirst(t *testing.T) {
	store := store{t.TempDir()}
	for number, at := range map[int]time.Time{1: noon.Add(time.Hour), 2: noon, 3: noon.Add(-time.Hour)} {
		request := requestAt(fmt.Sprintf("E%d", number), "a")
		request.Number, request.At = number, at
		if err := store.update("example/shop", number, func(record *Record) {
			record.add(request, noon)
			if number == 3 {
				record.NotBefore = noon.Add(time.Minute)
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	due, err := store.due(noon)
	if err != nil || len(due) != 2 || due[0].Number != 2 || due[1].Number != 1 {
		t.Errorf("%+v, %v", due, err)
	}
}

func TestADamagedRecordDoesNotStopTheOthers(t *testing.T) {
	store := store{t.TempDir()}
	for number := range 3 {
		request := requestAt(fmt.Sprintf("E%d", number), "a")
		if err := store.update("example/shop", number, func(record *Record) { record.add(request, noon) }); err != nil {
			t.Fatal(err)
		}
	}
	damaged := store.file("example/shop", 1)
	if err := os.WriteFile(damaged, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if due, err := store.due(noon); err != nil || len(due) != 2 {
		t.Errorf("%+v, %v", due, err)
	}
	if kept, _ := filepath.Glob(damaged + ".damaged"); len(kept) != 1 {
		t.Error("the damaged file is gone")
	}
}

func TestThePollerAndTheWorkerKeepEachOthersUpdates(t *testing.T) {
	store := store{t.TempDir()}
	var updates sync.WaitGroup
	for _, writer := range []string{"poller", "worker"} {
		updates.Go(func() {
			for i := range 10 {
				if err := store.update("example/shop", 101, func(record *Record) { record.add(requestAt(fmt.Sprint(writer, i), "a"), noon) }); err != nil {
					t.Error(err)
				}
			}
		})
	}
	updates.Wait()
	records, err := store.all()
	if err != nil || len(records) != 1 || len(records[0].SeenIDs) != 20 {
		t.Errorf("%+v, %v", records, err)
	}
}

func TestAMessageNamesWhoAskedForTheReview(t *testing.T) {
	for by, want := range map[string]string{
		"mona":    "@mona, for @octocat",
		"Octocat": "You, as @octocat",
	} {
		if got := askedBy(Request{By: by, Account: "octocat"}).Text; got != want {
			t.Errorf("asked by %s: %q, want %q", by, got, want)
		}
	}
}
