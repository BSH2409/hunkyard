package telemetry

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
)

func TestMain(m *testing.M) {
	if os.Getenv("TELEMETRY_HELPER") == "1" {
		for i := 0; i < 500; i++ {
			Record("command", map[string]any{"phase": "start", "i": i})
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// setup isolates the folder and config and clears cached state.
func setup(t *testing.T, env string) (cfg string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("HUNKYARD_TELEMETRY_DIR", filepath.Join(dir, "telemetry"))
	t.Setenv("HUNKYARD_TELEMETRY_DEBUG", "")
	if env == "" {
		os.Unsetenv("HUNKYARD_TELEMETRY")
	} else {
		t.Setenv("HUNKYARD_TELEMETRY", env)
	}
	cfg = filepath.Join(dir, "config.json")
	oldNow, oldPath := now, configPath
	configPath = func() string { return cfg }
	t.Cleanup(func() {
		now, configPath = oldNow, oldPath
		resetForTest()
	})
	resetForTest()
	return cfg
}

func readLines(t *testing.T, path string) [][]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out [][]byte
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			out = append(out, bytes.TrimSuffix(line, []byte("\n")))
		}
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestOffWritesNothing(t *testing.T) {
	setup(t, "")
	Record("command", map[string]any{"phase": "start"})
	if _, err := os.Stat(Dir()); !os.IsNotExist(err) {
		t.Fatalf("Dir exists while off: %v", err)
	}
}

func TestEnvOverridesConfig(t *testing.T) {
	cfg := setup(t, "1")
	os.WriteFile(cfg, []byte(`{"telemetry":false}`), 0o600)
	if !Enabled() {
		t.Error("env 1 over config false: want enabled")
	}
	cfg = setup(t, "0")
	os.WriteFile(cfg, []byte(`{"telemetry":true}`), 0o600)
	if Enabled() {
		t.Error("env 0 over config true: want disabled")
	}
	cfg = setup(t, "")
	os.WriteFile(cfg, []byte(`{"telemetry":true}`), 0o600)
	if !Enabled() {
		t.Error("config true: want enabled")
	}
}

func TestRecordEnvelope(t *testing.T) {
	setup(t, "1")
	loc := time.FixedZone("IST", 5*3600+1800)
	now = func() time.Time { return time.Date(2026, 12, 5, 18, 22, 1, 123_000_000, loc) }
	SetContext(Context{Host: "claude", Session: "abc123abc123", Repo: "1a2b3c4d5e6f"})
	t.Cleanup(func() { SetContext(Context{}) })
	Record("hook", map[string]any{"event": "Stop", "duration_ms": 7})

	file := filepath.Join(Dir(), "events-2026-12-05.jsonl")
	lines := readLines(t, file)
	if len(lines) != 1 {
		t.Fatalf("lines = %d", len(lines))
	}
	var ev map[string]any
	if err := json.Unmarshal(lines[0], &ev); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"v": float64(1), "ts": "2026-12-05T18:22:01.123+05:30", "kind": "hook",
		"pid": float64(os.Getpid()), "hunkyard": buildinfo.Version, "install": buildinfo.InstallSource(),
		"event": "Stop", "duration_ms": float64(7),
		"host": "claude", "session": "abc123abc123", "repo": "1a2b3c4d5e6f",
	}
	for k, v := range want {
		if ev[k] != v {
			t.Errorf("%s = %v (%T), want %v", k, ev[k], ev[k], v)
		}
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
			t.Errorf("file mode %v", fi.Mode().Perm())
		}
		if fi, _ := os.Stat(Dir()); fi.Mode().Perm() != 0o700 {
			t.Errorf("dir mode %v", fi.Mode().Perm())
		}
	}

	RecordFor(Context{}, "error", nil)
	lines = readLines(t, file)
	var ev2 map[string]any
	json.Unmarshal(lines[1], &ev2)
	for _, k := range []string{"host", "session", "repo"} {
		if _, ok := ev2[k]; ok {
			t.Errorf("empty context wrote %s", k)
		}
	}
}

func TestConcurrentAppendsStayWhole(t *testing.T) {
	setup(t, "1")
	var wg sync.WaitGroup
	for g := 0; g < 50; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				Record("command", map[string]any{"phase": "start", "pad": "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"})
			}
		}()
	}
	wg.Wait()
	assertWholeLines(t, 5000)
}

func assertWholeLines(t *testing.T, want int) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(Dir(), "events-*.jsonl"))
	total := 0
	for _, f := range files {
		for _, l := range readLines(t, f) {
			if !json.Valid(l) {
				t.Fatalf("invalid line: %q", l)
			}
			total++
		}
	}
	if total != want {
		t.Fatalf("lines = %d, want %d", total, want)
	}
}

func TestConcurrentProcessesStayWhole(t *testing.T) {
	setup(t, "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var cmds []*exec.Cmd
	for i := 0; i < 4; i++ {
		c := exec.Command(exe)
		c.Env = append(os.Environ(), "TELEMETRY_HELPER=1")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, c)
	}
	for _, c := range cmds {
		if err := c.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	assertWholeLines(t, 2000)
}

func TestSwitchFreshness(t *testing.T) {
	cfg := setup(t, "")
	os.WriteFile(cfg, []byte(`{"telemetry":true}`), 0o600)
	clock := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	now = func() time.Time { return clock }
	Record("command", nil)
	os.WriteFile(cfg, []byte(`{"telemetry":false}`), 0o600)
	Record("command", nil)
	clock = clock.Add(6 * time.Second)
	Record("command", nil)
	files, _ := filepath.Glob(filepath.Join(Dir(), "events-*.jsonl"))
	n := 0
	for _, f := range files {
		n += len(readLines(t, f))
	}
	if n != 2 {
		t.Fatalf("events = %d, want 2 (one before the 5s window ends, none after off)", n)
	}
}

func TestUnwritableDirIsSilent(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("permissions not enforced")
	}
	setup(t, "1")
	ro := filepath.Join(t.TempDir(), "ro")
	os.Mkdir(ro, 0o500)
	t.Setenv("HUNKYARD_TELEMETRY_DIR", filepath.Join(ro, "sub"))

	r, w, _ := os.Pipe()
	old := os.Stderr
	os.Stderr = w
	Record("command", nil)
	os.Stderr = old
	w.Close()
	out, _ := io.ReadAll(r)
	if len(out) != 0 {
		t.Errorf("stderr = %q", out)
	}
}
