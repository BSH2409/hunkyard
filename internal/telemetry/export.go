package telemetry

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/config"
)

// StatusReport describes the switch and the files on disk.
type StatusReport struct {
	Enabled bool   `json:"enabled"`
	Source  string `json:"source"` // "env", "config" or "default"
	Dir     string `json:"dir"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
	Oldest  string `json:"oldest"`
	Newest  string `json:"newest"`
}

type eventFile struct {
	name string
	date string
	size int64
}

// Status reports the switch, where it was set, and the stored files.
func Status() StatusReport {
	_ = Sweep(now())
	r := StatusReport{Enabled: Enabled(), Source: switchSource(), Dir: Dir()}
	files := listEventFiles(0)
	for _, f := range files {
		r.Files++
		r.Bytes += f.size
	}
	if len(files) > 0 {
		r.Oldest, r.Newest = files[0].date, files[len(files)-1].date
	}
	return r
}

func switchSource() string {
	readEnv()
	if envSet {
		return "env"
	}
	if data, err := os.ReadFile(configPath()); err == nil {
		var raw map[string]json.RawMessage
		if json.Unmarshal(data, &raw) == nil {
			if _, ok := raw["telemetry"]; ok {
				return "config"
			}
		}
	}
	return "default"
}

// EnvOverride reports whether HUNKYARD_TELEMETRY currently decides the switch.
func EnvOverride() bool {
	readEnv()
	return envSet
}

// SetEnabledInConfig writes the telemetry key of the global config, keeping
// every other key.
func SetEnabledInConfig(on bool) error {
	err := config.SaveGlobalConfig(func(m map[string]json.RawMessage) error {
		m["telemetry"] = json.RawMessage(strconv.FormatBool(on))
		return nil
	})
	mu.Lock()
	cfgState.checked = time.Time{}
	mu.Unlock()
	return err
}

// listEventFiles returns the event files, oldest first. days > 0 keeps the
// last days local calendar days, today included.
func listEventFiles(days int) []eventFile {
	entries, err := os.ReadDir(Dir())
	if err != nil {
		return nil
	}
	t := now()
	earliest := ""
	if days > 0 {
		earliest = t.AddDate(0, 0, -(days - 1)).Format(dateLayout)
	}
	var out []eventFile
	for _, e := range entries {
		day, _, ok := parseEventsName(e.Name(), t.Location())
		if !ok {
			continue
		}
		date := day.Format(dateLayout)
		if date < earliest {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, eventFile{name: e.Name(), date: date, size: fi.Size()})
	}
	slices.SortFunc(out, func(a, b eventFile) int {
		if a.date != b.date {
			return strings.Compare(a.date, b.date)
		}
		return strings.Compare(a.name, b.name)
	})
	return out
}

// Export writes a tar.gz of the event files of the last days days (0 = all)
// plus summary.json, and returns its absolute path. An empty out means
// ./hunkyard-telemetry-<date>.tar.gz.
func Export(out string, days int) (string, error) {
	if Dir() == "" {
		return "", errors.New("no home directory, so there is no telemetry folder")
	}
	_ = Sweep(now())
	if out == "" {
		out = "hunkyard-telemetry-" + now().Format(dateLayout) + ".tar.gz"
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return "", err
	}
	files := listEventFiles(days)
	f, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return "", err
	}
	if err := writeBundle(f, files); err != nil {
		f.Close()
		os.Remove(abs)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(abs)
		return "", err
	}
	return abs, nil
}

func writeBundle(w io.Writer, files []eventFile) error {
	zw := gzip.NewWriter(w)
	tw := tar.NewWriter(zw)
	counts := map[string]int{}
	for _, ef := range files {
		data, err := os.ReadFile(filepath.Join(Dir(), ef.name))
		if err != nil {
			return err
		}
		if err := addEntry(tw, ef.name, data); err != nil {
			return err
		}
		events := data
		if filepath.Ext(ef.name) == ".gz" {
			if events, err = gunzip(data); err != nil {
				return fmt.Errorf("%s: %w", ef.name, err)
			}
		}
		countKinds(events, counts)
	}
	summary := map[string]any{
		"hunkyard": buildinfo.Version,
		"os":       runtime.GOOS,
		"arch":     runtime.GOARCH,
		"install":  buildinfo.InstallSource(),
		"from":     "",
		"to":       "",
		"counts":   counts,
	}
	if len(files) > 0 {
		summary["from"], summary["to"] = files[0].date, files[len(files)-1].date
	}
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	if err := addEntry(tw, "summary.json", append(data, '\n')); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return zw.Close()
}

func addEntry(tw *tar.Writer, name string, data []byte) error {
	hdr := &tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: now()}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

func gunzip(data []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

// countKinds tallies events by kind, skipping lines that do not parse.
func countKinds(data []byte, counts map[string]int) {
	r := bufio.NewReader(bytes.NewReader(data))
	for {
		line, err := r.ReadBytes('\n')
		var ev struct {
			Kind string `json:"kind"`
		}
		if len(line) > 0 && json.Unmarshal(line, &ev) == nil && ev.Kind != "" {
			counts[ev.Kind]++
		}
		if err != nil {
			return
		}
	}
}
