package session

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"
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

func TestReviewLockIsTheSameThroughASymlink(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	direct, err := reviewLockPath(filepath.Join(real, "review-key"))
	if err != nil {
		t.Fatal(err)
	}
	linked, err := reviewLockPath(filepath.Join(link, "review-key"))
	if err != nil {
		t.Fatal(err)
	}
	if direct != linked {
		t.Fatalf("lock paths differ: %s and %s", direct, linked)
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
