package telemetry

import (
	"compress/gzip"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const (
	compressAfterDays = 7
	deleteAfterDays   = 56
	dateLayout        = "2006-01-02"
)

var hookProcess atomic.Bool

// MarkHookProcess keeps this process from sweeping: hooks must stay fast.
func MarkHookProcess() { hookProcess.Store(true) }

// Sweep gzips daily files seven or more days old and deletes archives older
// than eight weeks, measured in calendar days against t. Files dated today or
// later are never touched. A sweep already running elsewhere makes this a no-op.
func Sweep(t time.Time) error {
	dir := Dir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".rotate.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if ok, err := tryLockFile(lock); !ok || err != nil {
		return err
	}
	touchSweepMarker(dir)
	today := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	var firstErr error
	for _, e := range entries {
		if err := sweepEntry(dir, e.Name(), today); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

const (
	sweepMarker   = ".last-sweep"
	sweepInterval = 24 * time.Hour
)

func touchSweepMarker(dir string) {
	p := filepath.Join(dir, sweepMarker)
	t := now()
	if os.Chtimes(p, t, t) != nil {
		if f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE, 0o600); err == nil {
			f.Close()
		}
	}
}

// SweepIfStale sweeps when the marker file is missing or older than a day. The
// SessionStart hook calls it, so a machine that only runs hooks still rotates
// its files. Errors are swallowed.
func SweepIfStale() {
	if !Enabled() {
		return
	}
	dir := Dir()
	if dir == "" {
		return
	}
	if fi, err := os.Stat(filepath.Join(dir, sweepMarker)); err == nil && now().Sub(fi.ModTime()) < sweepInterval {
		return
	}
	if err := Sweep(now()); err != nil {
		debugFailure(err)
	}
}

func sweepEntry(dir, name string, today time.Time) error {
	path := filepath.Join(dir, name)
	if strings.HasPrefix(name, "events-") && strings.HasSuffix(name, ".gz.tmp") {
		return os.Remove(path)
	}
	day, gz, ok := parseEventsName(name, today.Location())
	if !ok {
		return nil
	}
	age := int(math.Round(today.Sub(day).Hours() / 24))
	switch {
	case gz && age > deleteAfterDays:
		return os.Remove(path)
	case !gz && age >= compressAfterDays:
		return compressFile(path)
	}
	return nil
}

// parseEventsName reads the local date from events-YYYY-MM-DD.jsonl[.gz].
func parseEventsName(name string, loc *time.Location) (day time.Time, gz, ok bool) {
	rest, found := strings.CutPrefix(name, "events-")
	if !found {
		return day, false, false
	}
	if r, isGz := strings.CutSuffix(rest, ".jsonl.gz"); isGz {
		rest, gz = r, true
	} else if r, isPlain := strings.CutSuffix(rest, ".jsonl"); isPlain {
		rest = r
	} else {
		return day, false, false
	}
	day, err := time.ParseInLocation(dateLayout, rest, loc)
	return day, gz, err == nil
}

// compressFile writes path+".gz" through a temporary file so a crash never
// leaves a half-written archive, then removes the original.
func compressFile(path string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	tmp := path + ".gz.tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		in.Close()
		return err
	}
	zw := gzip.NewWriter(out)
	_, err = io.Copy(zw, in)
	// Windows cannot remove a file that is still open.
	in.Close()
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if serr := out.Sync(); err == nil {
		err = serr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path+".gz")
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Remove(path)
}
