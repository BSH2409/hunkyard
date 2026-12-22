package session

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestReviewLockAdmitsOneWriterAtATime(t *testing.T) {
	identity := filepath.Join(t.TempDir(), "review-key")
	counter := filepath.Join(t.TempDir(), "counter")
	if err := os.WriteFile(counter, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	const writers = 40
	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() {
			if err := WithReviewLock(identity, func() error {
				data, err := os.ReadFile(counter)
				if err != nil {
					return err
				}
				n, err := strconv.Atoi(string(data))
				if err != nil {
					return err
				}
				runtime.Gosched()
				return os.WriteFile(counter, []byte(strconv.Itoa(n+1)), 0o600)
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if data, _ := os.ReadFile(counter); string(data) != strconv.Itoa(writers) {
		t.Fatalf("counter = %s, want %d: writers overlapped", data, writers)
	}
	if _, err := os.Stat(identity); !os.IsNotExist(err) {
		t.Fatal("locking created the review folder")
	}
}

// lockWaits reports an error unless locking other waits for a holder of held.
func lockWaits(t *testing.T, held, other string) {
	t.Helper()
	finished := make(chan error, 1)
	if err := WithReviewLock(held, func() error {
		go func() { finished <- WithReviewLock(other, func() error { return nil }) }()
		select {
		case <-finished:
			t.Error("the second writer did not wait")
			finished <- nil
		case <-time.After(200 * time.Millisecond):
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}

func TestReviewLockIsTheSameThroughASymlink(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	lockWaits(t, filepath.Join(real, "review-key"), filepath.Join(link, "review-key"))
}

func TestReviewLockNeedsNoHomeFolder(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	if err := os.WriteFile(home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	testutil.SetHome(t, home)
	identity := filepath.Join(t.TempDir(), "out", "reviews", "review-key")
	if err := WithReviewLock(identity, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestReviewLockWaitsForADaemonOfAnEarlierRelease(t *testing.T) {
	identity := filepath.Join(t.TempDir(), "review-key")
	if err := os.Mkdir(identity, 0o700); err != nil {
		t.Fatal(err)
	}
	daemonLock, err := os.OpenFile(filepath.Join(identity, "review.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := flockExclusive(daemonLock); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- WithReviewLock(identity, func() error { return nil }) }()
	select {
	case <-finished:
		t.Fatal("the write did not wait for the lock inside the review folder")
	case <-time.After(200 * time.Millisecond):
	}
	daemonLock.Close()
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}
