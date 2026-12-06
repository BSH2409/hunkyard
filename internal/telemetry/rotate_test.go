package telemetry

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var sweepDay = time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local)

func writeTelemetryFile(t *testing.T, name, body string) string {
	t.Helper()
	dir := Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestSweepCompressesAfterSevenDays(t *testing.T) {
	setup(t, "1")
	days := []string{"2026-11-27", "2026-11-28", "2026-11-29", "2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05"}
	for _, d := range days {
		writeTelemetryFile(t, "events-"+d+".jsonl", "{\"d\":\""+d+"\"}\n")
	}
	if err := Sweep(sweepDay); err != nil {
		t.Fatal(err)
	}
	for i, d := range days {
		plain := filepath.Join(Dir(), "events-"+d+".jsonl")
		gz := plain + ".gz"
		if i < 2 {
			if exists(plain) || !exists(gz) {
				t.Fatalf("%s not compressed", d)
			}
			f, _ := os.Open(gz)
			zr, err := gzip.NewReader(f)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(zr)
			f.Close()
			if want := "{\"d\":\"" + d + "\"}\n"; string(b) != want {
				t.Fatalf("%s decompressed %q", d, b)
			}
		} else if !exists(plain) || exists(gz) {
			t.Fatalf("%s should stay plain", d)
		}
	}
}

func TestSweepDeletesAfterEightWeeks(t *testing.T) {
	setup(t, "1")
	old := writeTelemetryFile(t, "events-2026-10-09.jsonl.gz", "x")
	kept := writeTelemetryFile(t, "events-2026-10-10.jsonl.gz", "x")
	if err := Sweep(sweepDay); err != nil {
		t.Fatal(err)
	}
	if exists(old) || !exists(kept) {
		t.Fatalf("old exists=%v kept exists=%v", exists(old), exists(kept))
	}
}

func TestSweepIgnoresUndatable(t *testing.T) {
	setup(t, "1")
	a := writeTelemetryFile(t, "notes.txt", "x")
	b := writeTelemetryFile(t, "events-latest.jsonl", "x")
	c := writeTelemetryFile(t, "events-2026-12-05.jsonl", "x")
	tmp := writeTelemetryFile(t, "events-2026-11-01.jsonl.gz.tmp", "x")
	if err := Sweep(sweepDay); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{a, b, c} {
		if !exists(p) {
			t.Fatalf("%s removed", p)
		}
	}
	if exists(tmp) {
		t.Fatal("stray tmp kept")
	}
}

func TestSweepNeverTouchesToday(t *testing.T) {
	setup(t, "1")
	p := writeTelemetryFile(t, "events-2026-12-05.jsonl", "x")
	if err := Sweep(sweepDay.AddDate(0, 0, -30)); err != nil {
		t.Fatal(err)
	}
	if !exists(p) {
		t.Fatal("file dated after the clock was touched")
	}
}

func TestSweepLockContentionSkips(t *testing.T) {
	setup(t, "1")
	p := writeTelemetryFile(t, "events-2026-11-01.jsonl", "x")
	lock, err := os.OpenFile(filepath.Join(Dir(), ".rotate.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if ok, err := tryLockFile(lock); !ok || err != nil {
		t.Fatalf("lock: %v %v", ok, err)
	}
	if err := Sweep(sweepDay); err != nil {
		t.Fatal(err)
	}
	if !exists(p) {
		t.Fatal("swept while locked")
	}
}

func TestRecordSweepsOldFiles(t *testing.T) {
	setup(t, "1")
	hookProcess.Store(false)
	now = func() time.Time { return sweepDay }
	p := writeTelemetryFile(t, "events-2026-11-27.jsonl", "x")
	Record("command", nil)
	if exists(p) || !exists(p+".gz") {
		t.Fatal("first event of the day did not compress the old file")
	}
	second := writeTelemetryFile(t, "events-2026-11-26.jsonl", "x")
	Record("command", nil)
	if !exists(second) {
		t.Fatal("second event of the day swept again")
	}
}

func TestHookProcessNeverSweeps(t *testing.T) {
	setup(t, "1")
	hookProcess.Store(false)
	t.Cleanup(func() { hookProcess.Store(false) })
	now = func() time.Time { return sweepDay }
	p := writeTelemetryFile(t, "events-2026-11-27.jsonl", "x")
	MarkHookProcess()
	Record("command", nil)
	if !exists(p) || exists(p+".gz") {
		t.Fatal("hook process swept")
	}
}

func TestSweepIfStale(t *testing.T) {
	setup(t, "1")
	old := time.Now().AddDate(0, 0, -10).Format(dateLayout)
	plain := writeTelemetryFile(t, "events-"+old+".jsonl", "x\n")
	marker := filepath.Join(Dir(), sweepMarker)

	// Fresh marker: nothing happens.
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	SweepIfStale()
	if !exists(plain) || exists(plain+".gz") {
		t.Fatal("swept despite a fresh marker")
	}

	// Marker older than a day: sweep and refresh the marker.
	stale := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(marker, stale, stale); err != nil {
		t.Fatal(err)
	}
	SweepIfStale()
	if exists(plain) || !exists(plain+".gz") {
		t.Fatal("stale marker did not sweep")
	}
	if fi, err := os.Stat(marker); err != nil || time.Since(fi.ModTime()) > time.Minute {
		t.Fatalf("marker not refreshed: %v", err)
	}
}

func TestSweepIfStaleMissingMarkerWritesIt(t *testing.T) {
	setup(t, "1")
	old := time.Now().AddDate(0, 0, -10).Format(dateLayout)
	plain := writeTelemetryFile(t, "events-"+old+".jsonl", "x\n")
	SweepIfStale()
	if !exists(plain+".gz") || !exists(filepath.Join(Dir(), sweepMarker)) {
		t.Fatal("missing marker should sweep and write the marker")
	}
}

func TestSweepIfStaleDisabled(t *testing.T) {
	setup(t, "0")
	old := time.Now().AddDate(0, 0, -10).Format(dateLayout)
	plain := writeTelemetryFile(t, "events-"+old+".jsonl", "x\n")
	SweepIfStale()
	if !exists(plain) {
		t.Fatal("swept while disabled")
	}
}

func TestNoHomeMeansNoTelemetryDir(t *testing.T) {
	setup(t, "1")
	t.Setenv("HUNKYARD_TELEMETRY_DIR", "")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if Dir() != "" {
		t.Skipf("home dir resolved to %q on this platform", Dir())
	}
	Record("command", map[string]any{"phase": "start"})
	if err := Sweep(sweepDay); err != nil {
		t.Fatal(err)
	}
	SweepIfStale()
	if st := Status(); st.Files != 0 || st.Dir != "" {
		t.Fatalf("status = %+v", st)
	}
	if _, err := Export(filepath.Join(t.TempDir(), "x.tar.gz"), 0); err == nil {
		t.Fatal("Export should fail without a telemetry folder")
	}
}
