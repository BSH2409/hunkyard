package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/localonly"
)

// Uses the slug directly as the directory name (not a hash) for human
// readability.
func planStorageDir(slug string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determining home directory: %w", err)
	}
	root := filepath.Join(home, ".hunkyard", "plans")
	if localonly.Enabled() {
		if owner := feedback.CurrentIdentity(); owner.Kind != "terminal" {
			root = filepath.Join(root, owner.Key)
		}
	}
	return filepath.Join(root, slug), nil
}

func PlanSessionKey(cwd, slug string) string {
	h := sha256.New()
	h.Write([]byte(cwd))
	h.Write([]byte{0})
	h.Write([]byte("__plan:" + slug))
	return daemon.OwnerScopedKey(hex.EncodeToString(h.Sum(nil))[:12])
}

var nonAlphaNum = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = nonAlphaNum.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return s
}

func savePlanVersion(dir string, content []byte) (int, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, fmt.Errorf("creating plan storage dir: %w", err)
	}

	ver := latestPlanVersion(dir) + 1
	versionPath := filepath.Join(dir, fmt.Sprintf("v%03d.md", ver))
	currentPath := filepath.Join(dir, "current.md")

	if err := os.WriteFile(versionPath, content, 0644); err != nil {
		return 0, fmt.Errorf("writing version %d: %w", ver, err)
	}
	if err := os.WriteFile(currentPath, content, 0644); err != nil {
		return 0, fmt.Errorf("writing current.md: %w", err)
	}

	return ver, nil
}

func latestPlanVersion(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}

	max := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "v") || !strings.HasSuffix(name, ".md") {
			continue
		}
		numStr := strings.TrimPrefix(strings.TrimSuffix(name, ".md"), "v")
		var n int
		if _, err := fmt.Sscanf(numStr, "%d", &n); err == nil && n > max {
			max = n
		}
	}
	return max
}

type PlanDaemonFlags struct {
	Port                        int
	Host                        string
	PublicURL                   string
	AllowUnauthenticatedNetwork bool
	NoOpen                      bool
	Quiet                       bool
}

func BuildPlanDaemonArgs(currentPath, storageDir, slug string, flags PlanDaemonFlags) []string {
	args := appendPlanDaemonFlags(nil, flags)
	args = append(args, "--plan-dir", storageDir)
	args = append(args, "--name", slug)
	args = append(args, currentPath)
	return args
}

func appendPlanDaemonFlags(args []string, f PlanDaemonFlags) []string {
	if f.Port != 0 {
		args = append(args, "--port", strconv.Itoa(f.Port))
	}
	if f.Host != "" {
		args = append(args, "--host", f.Host)
	}
	if f.PublicURL != "" {
		args = append(args, "--public-url", f.PublicURL)
	}
	if f.AllowUnauthenticatedNetwork {
		args = append(args, "--"+config.AllowUnauthenticatedNetworkFlag)
	}
	if f.NoOpen {
		args = append(args, "--no-open")
	}
	if f.Quiet {
		args = append(args, "--quiet")
	}
	return args
}

// The plan is stored outside the repository it was started in, so the session
// has no VCS.
func ApplyPlanOverrides(s *Session, planDir, slug string) {
	s.Mode = "plan"
	s.PlanDir = planDir
	s.OutputDir = planDir
	s.RepoRoot = planDir
	s.VCS = nil
	for _, f := range s.Files {
		f.Path = slug + ".md"
	}
}

func resolveSlug(content []byte) string {
	date := time.Now().Format("2006-01-02")

	for _, line := range strings.SplitN(string(content), "\n", 30) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# ") {
			heading := strings.TrimPrefix(line, "# ")
			if s := slugify(heading); s != "" {
				return s + "-" + date
			}
		}
	}

	return "plan-" + time.Now().Format("2006-01-02-150405")
}

func planSessionsFile() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determining home directory: %w", err)
	}
	return filepath.Join(home, ".hunkyard", "plan-sessions.json"), nil
}

type planSessionMapping struct {
	Slug      string `json:"slug"`
	CreatedAt string `json:"created_at"`
}

func lookupPlanSlug(sessionID string) (string, bool) {
	path, err := planSessionsFile()
	if err != nil {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var m map[string]planSessionMapping
	if err := json.Unmarshal(data, &m); err != nil {
		return "", false
	}
	entry, ok := m[sessionID]
	if !ok {
		return "", false
	}
	return entry.Slug, true
}

func acquirePlanSessionsLock(path string) (*os.File, error) {
	lockPath := path + ".lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0755); err != nil {
		return nil, fmt.Errorf("creating plan sessions directory: %w", err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return nil, fmt.Errorf("opening plan sessions lock: %w", err)
	}
	if err := flockExclusive(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("acquiring plan sessions lock: %w", err)
	}
	return f, nil
}

func releasePlanSessionsLock(f *os.File) {
	_ = funlock(f)
	f.Close()
}

func readPlanSessions(path string) (map[string]planSessionMapping, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return make(map[string]planSessionMapping), nil
		}
		return nil, fmt.Errorf("reading plan sessions: %w", err)
	}
	var m map[string]planSessionMapping
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parsing plan sessions %s: %w", path, err)
	}
	if m == nil {
		m = make(map[string]planSessionMapping)
	}
	return m, nil
}

// Returns an error if the existing file contains corrupt JSON rather than
// silently overwriting it.
func savePlanSlug(sessionID, slug string) error {
	path, err := planSessionsFile()
	if err != nil {
		return err
	}

	lock, err := acquirePlanSessionsLock(path)
	if err != nil {
		return err
	}
	defer releasePlanSessionsLock(lock)

	m, err := readPlanSessions(path)
	if err != nil {
		return err
	}

	m[sessionID] = planSessionMapping{
		Slug:      slug,
		CreatedAt: time.Now().Format(time.RFC3339),
	}

	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	for k, v := range m {
		if t, err := time.Parse(time.RFC3339, v.CreatedAt); err == nil && t.Before(cutoff) {
			delete(m, k)
		}
	}

	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}

	// Without fsync before rename, a power loss between rename and the kernel
	// flushing the data block leaves a zero-byte file on disk.
	if err := AtomicWriteFile(path, out, 0o644); err != nil {
		return fmt.Errorf("writing plan sessions: %w", err)
	}
	return nil
}

func isStdinPipe() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice == 0
}
