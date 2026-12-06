// Package telemetry appends opt-in, local-only usage events to
// ~/.hunkyard/telemetry. It records counts, identifiers, durations and enums,
// never free text from the user, the agent or the repository.
package telemetry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/config"
)

const (
	schemaVersion   = 1
	recheckInterval = 5 * time.Second
)

// Context holds identifiers already hashed by the caller.
type Context struct{ Host, Session, Repo string }

var (
	now        = time.Now
	configPath = config.GlobalConfigPath

	mu         sync.Mutex
	processCtx Context

	envOnce    sync.Once
	envSet     bool
	envEnabled bool

	cfgState struct {
		checked time.Time
		mtime   time.Time
		size    int64
		exists  bool
		enabled bool
	}

	debugOnce sync.Once

	lastSweepDay string
)

// Enabled reports whether events are recorded. HUNKYARD_TELEMETRY=1|0 wins
// and is read once; the global config is re-checked at most every 5 seconds so
// turning telemetry off reaches a long-running daemon.
func Enabled() bool {
	readEnv()
	if envSet {
		return envEnabled
	}
	mu.Lock()
	defer mu.Unlock()
	t := now()
	if !cfgState.checked.IsZero() && t.Sub(cfgState.checked) < recheckInterval {
		return cfgState.enabled
	}
	cfgState.checked = t
	fi, err := os.Stat(configPath())
	if err != nil {
		cfgState.exists, cfgState.enabled = false, false
		return false
	}
	if cfgState.exists && fi.ModTime().Equal(cfgState.mtime) && fi.Size() == cfgState.size {
		return cfgState.enabled
	}
	cfgState.exists, cfgState.mtime, cfgState.size = true, fi.ModTime(), fi.Size()
	cfgState.enabled = readConfigSwitch(configPath())
	return cfgState.enabled
}

func readEnv() {
	envOnce.Do(func() {
		switch os.Getenv("HUNKYARD_TELEMETRY") {
		case "1":
			envSet, envEnabled = true, true
		case "0":
			envSet, envEnabled = true, false
		}
	})
}

// readConfigSwitch parses only the telemetry key so a malformed or unrelated
// config entry cannot print warnings from every event.
func readConfigSwitch(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var c struct {
		Telemetry bool `json:"telemetry"`
	}
	if json.Unmarshal(data, &c) != nil {
		return false
	}
	return c.Telemetry
}

// SetContext sets the identifiers Record adds to every event of this process.
func SetContext(c Context) {
	mu.Lock()
	processCtx = c
	mu.Unlock()
}

// Record appends one event using the process context.
func Record(kind string, fields map[string]any) {
	mu.Lock()
	c := processCtx
	mu.Unlock()
	RecordFor(c, kind, fields)
}

// RecordFor appends one event with an explicit context. Failures are swallowed.
func RecordFor(c Context, kind string, fields map[string]any) {
	if !Enabled() {
		return
	}
	if err := appendEvent(c, kind, fields); err != nil {
		debugFailure(err)
		return
	}
	sweepOncePerDay()
}

// sweepOncePerDay runs Sweep for the first event of each local day, never in a
// hook process.
func sweepOncePerDay() {
	if hookProcess.Load() {
		return
	}
	t := now()
	day := t.Format(dateLayout)
	mu.Lock()
	due := lastSweepDay != day
	lastSweepDay = day
	mu.Unlock()
	if due {
		if err := Sweep(t); err != nil {
			debugFailure(err)
		}
	}
}

func appendEvent(c Context, kind string, fields map[string]any) error {
	t := now()
	ev := make(map[string]any, len(fields)+9)
	for k, v := range fields {
		ev[k] = v
	}
	ev["v"] = schemaVersion
	ev["ts"] = t.Format("2006-01-02T15:04:05.000Z07:00")
	ev["kind"] = kind
	ev["pid"] = os.Getpid()
	ev["hunkyard"] = buildinfo.Version
	ev["install"] = buildinfo.InstallSource()
	if c.Host != "" {
		ev["host"] = c.Host
	}
	if c.Session != "" {
		ev["session"] = c.Session
	}
	if c.Repo != "" {
		ev["repo"] = c.Repo
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	dir := Dir()
	if dir == "" {
		return errors.New("no telemetry directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return appendLine(filepath.Join(dir, "events-"+t.Format("2006-01-02")+".jsonl"), append(line, '\n'))
}

// Dir is the telemetry folder, or "" when there is no home directory: events
// are then dropped rather than written somewhere shared.
func Dir() string {
	if d := os.Getenv("HUNKYARD_TELEMETRY_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".hunkyard", "telemetry")
}

// Since returns the milliseconds elapsed since start.
func Since(start time.Time) int64 {
	return now().Sub(start).Milliseconds()
}

func debugFailure(err error) {
	if os.Getenv("HUNKYARD_TELEMETRY_DEBUG") != "1" {
		return
	}
	debugOnce.Do(func() {
		fmt.Fprintf(os.Stderr, "hunkyard: telemetry: %v\n", err)
	})
}

// resetForTest clears cached switch state and the process context.
func resetForTest() {
	envOnce = sync.Once{}
	envSet, envEnabled = false, false
	debugOnce = sync.Once{}
	hookProcess.Store(false)
	mu.Lock()
	cfgState.checked, cfgState.mtime, cfgState.size = time.Time{}, time.Time{}, 0
	cfgState.exists, cfgState.enabled = false, false
	processCtx = Context{}
	lastSweepDay = ""
	mu.Unlock()
}
