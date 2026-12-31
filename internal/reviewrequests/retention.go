package reviewrequests

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
)

const (
	unusedCloneDays = 14
	keptDays        = 30
	repackDays      = 7
	logLimit        = 5 << 20
)

// clonesLimit is for the private copies of all repositories together.
var clonesLimit int64 = 3 << 30

// LogFile is where the poller and the worker write what went wrong.
func LogFile(home string) string { return filepath.Join(folderIn(home), "poll.log") }

func cleanDaily(ctx context.Context, home string, now time.Time) error {
	state, err := readPollState(home)
	if err != nil || now.Sub(state.CleanedAt) < 24*time.Hour {
		return err
	}
	if err := clean(ctx, home, now); err != nil {
		return err
	}
	return changePollState(home, func(state *pollState) { state.CleanedAt = now })
}

func clean(ctx context.Context, home string, now time.Time) error {
	return errors.Join(cleanClones(ctx, home, now), cleanRecords(ctx, home, now), cleanLogsAndDamaged(home, now))
}

// whileIdle does nothing during a review, which uses the copies.
func whileIdle(home string, do func() error) (isIdle bool, err error) {
	unlock, err := config.TryLockFile(filepath.Join(home, ".hunkyard", "locks", "review-requests-worker.lock"))
	if err != nil || unlock == nil {
		return false, err
	}
	defer unlock()
	return true, do()
}

type clone struct {
	path   string
	usedAt time.Time
	size   int64
}

func cleanClones(ctx context.Context, home string, now time.Time) error {
	_, err := whileIdle(home, func() error {
		folder := filepath.Join(folderIn(home), "clones")
		entries, err := os.ReadDir(folder)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		var copies []clone
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			copied := clone{path: filepath.Join(folder, entry.Name()), usedAt: info.ModTime()}
			if now.Sub(copied.usedAt) > unusedCloneDays*24*time.Hour {
				if err := os.RemoveAll(copied.path); err != nil {
					return err
				}
				continue
			}
			if err := repack(ctx, copied, now); err != nil {
				return err
			}
			copied.size = sizeOf(copied.path)
			copies = append(copies, copied)
		}
		slices.SortFunc(copies, func(a, b clone) int { return b.usedAt.Compare(a.usedAt) })
		var total int64
		for _, copied := range copies {
			if total += copied.size; total > clonesLimit {
				if err := os.RemoveAll(copied.path); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return err
}

// repack drops the commits of finished reviews from a copy, once a week.
func repack(ctx context.Context, copied clone, now time.Time) error {
	mark := filepath.Join(copied.path, "hunkyard-repacked")
	if info, err := os.Stat(mark); err == nil && now.Sub(info.ModTime()) < repackDays*24*time.Hour {
		return nil
	}
	if _, err := os.Stat(filepath.Join(copied.path, "HEAD")); errors.Is(err, os.ErrNotExist) {
		return nil // The first fetch never finished.
	} else if err != nil {
		return err
	}
	if _, err := (gitCopy{clone: copied.path}).run(ctx, "gc", "--quiet", "--prune=now"); err != nil {
		return err
	}
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		return err
	}
	// The folder's time is the time of the last review.
	return errors.Join(os.Chtimes(mark, now, now), os.Chtimes(copied.path, copied.usedAt, copied.usedAt))
}

func cleanRecords(ctx context.Context, home string, now time.Time) error {
	kept := store{home}
	records, err := kept.all()
	if err != nil {
		return err
	}
	cutoff := now.AddDate(0, 0, -keptDays)
	for _, record := range records {
		if record.State != Idle || len(record.Unsent) > 0 || record.LastActivity.After(cutoff) {
			continue
		}
		if len(record.Findings) > 0 || record.PostedReview != "" {
			if err := kept.update(record.Repository, record.Number, func(record *Record) { record.Findings, record.PostedReview = nil, "" }); err != nil {
				return err
			}
		}
		if preferences.IsNetworkUp() && wasClosedBefore(ctx, record, cutoff) {
			if err := os.Remove(kept.file(record.Repository, record.Number)); err != nil {
				return err
			}
		}
	}
	return nil
}

// wasClosedBefore keeps a record whenever GitHub gives no clear answer: without it,
// an old request could start a second review.
func wasClosedBefore(ctx context.Context, record Record, then time.Time) bool {
	signedIn, err := signIn(ctx, record.Account)
	if err != nil {
		return false
	}
	pull, err := signedIn.pull(ctx, record.Repository, record.Number)
	return err == nil && !pull.ClosedAt.IsZero() && pull.ClosedAt.Before(then)
}

func cleanLogsAndDamaged(home string, now time.Time) error {
	log := LogFile(home)
	if info, err := os.Stat(log); err == nil && info.Size() > logLimit/2 {
		if err := os.Rename(log, log+".old"); err != nil {
			return err
		}
	}
	damaged, err := filepath.Glob(filepath.Join(folderIn(home), "pulls", "*.damaged"))
	if err != nil {
		return err
	}
	for _, path := range append(damaged, log, log+".old") {
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if now.Sub(info.ModTime()) > keptDays*24*time.Hour || info.Size() > logLimit {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func removeCopies(home string) error {
	return errors.Join(os.RemoveAll(filepath.Join(folderIn(home), "clones")), os.RemoveAll(filepath.Join(folderIn(home), "checkouts")))
}

// dropWork deletes the private copies and what waits for a review, which must not
// start when the tool is switched on again later.
func dropWork(home string) error {
	records, err := store{home}.all()
	if err != nil {
		return err
	}
	for _, record := range records {
		if record.State != Idle {
			if err := (store{home}).update(record.Repository, record.Number, func(record *Record) { record.dismiss(time.Now()) }); err != nil {
				return err
			}
		}
	}
	return removeCopies(home)
}

// Stop drops the work. A review that is running does it at its end.
func Stop(home string) error {
	_, err := whileIdle(home, func() error { return dropWork(home) })
	return err
}

// Clear deletes everything about past reviews. Requests count from now on, so the
// old ones do not come back.
func Clear(home string, now time.Time) error {
	// A poll that is running would bring back what it has already found.
	unlock, err := config.LockFile(pollLock(home))
	if err != nil {
		return err
	}
	defer unlock()
	isIdle, err := whileIdle(home, func() error {
		if err := changePollState(home, func(state *pollState) {
			for login, watched := range state.Accounts {
				watched.StartedAt = now
				state.Accounts[login] = watched
			}
		}); err != nil {
			return err
		}
		return errors.Join(removeCopies(home), os.RemoveAll(filepath.Join(folderIn(home), "pulls")), removeLogs(home))
	})
	if err == nil && !isIdle {
		return errors.New("a review is running. Try again when it has finished, or switch the tool off first")
	}
	return err
}

func removeLogs(home string) error {
	for _, path := range []string{LogFile(home), LogFile(home) + ".old"} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Reviews lists the records, the latest first, and the space that all files use.
func Reviews(home string) ([]Record, int64, error) {
	records, err := store{home}.all()
	slices.SortFunc(records, func(a, b Record) int {
		if order := b.LastActivity.Compare(a.LastActivity); order != 0 {
			return order
		}
		return strings.Compare(a.Repository, b.Repository)
	})
	return records, sizeOf(folderIn(home)), err
}

func sizeOf(folder string) int64 {
	var size int64
	_ = filepath.WalkDir(folder, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // A file that has just gone takes no space.
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			size += info.Size()
		}
		return nil
	})
	return size
}
