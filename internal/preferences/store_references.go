package preferences

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
)

// ClaudeProfiles lists the Claude Code config folders on this machine: the
// default ~/.claude, ~/.claude-* beside it, and the one in use.
func ClaudeProfiles(home string) []string {
	profiles := []string{filepath.Join(home, ".claude")}
	siblings, _ := filepath.Glob(filepath.Join(home, ".claude-*"))
	for _, dir := range append(siblings, os.Getenv("CLAUDE_CONFIG_DIR")) {
		if dir != "" && !slices.Contains(profiles, dir) {
			profiles = append(profiles, dir)
		}
	}
	return profiles
}

// settleMovedStore brings what is outside the store in line with its new
// place. The rules are safe by then, so it goes on past a step that fails and
// keeps the reason for the user in s.moveProblem.
func (s *Store) settleMovedStore() error {
	var problems []error
	note := func(advice string, err error) {
		if err != nil {
			problems = append(problems, fmt.Errorf("%w; %s", err, advice))
		}
	}
	note("run: hunkyard preferences install-cron", s.updateMovedCrontab())
	if home, err := os.UserHomeDir(); err == nil {
		for _, profile := range ClaudeProfiles(home) {
			settings := filepath.Join(profile, "settings.json")
			note("run: hunkyard preferences install-hook --host claude", s.updateMovedSettings(settings))
			removeStrayLock(settings + ".hunkyard.lock")
			problems = append(problems, staleInstructions(filepath.Join(profile, "CLAUDE.md")))
		}
	}
	if codex, err := hostHome("CODEX_HOME", ".codex"); err == nil {
		removeStrayLock(filepath.Join(codex, "hooks.json.hunkyard.lock"))
		problems = append(problems, staleInstructions(filepath.Join(codex, "AGENTS.md")))
	}
	removeStrayLock(config.GlobalConfigPath() + ".lock")
	note("delete "+filepath.Join(s.config.agentsRoot, "persona")+" yourself", s.removePersonaCopies())
	note("stop older Hunkyard processes with: hunkyard stop --all", s.leaveMovedNotice())
	s.moveProblem = errors.Join(problems...)
	return nil
}

var earlierNames = regexp.MustCompile(`\b(hunkyard|learn)-preferences\b|PREFERENCES_HOME:-[^}]*/\.agents\b`)

// staleInstructions reports where a file of the user's own instructions names
// the skill or folder of earlier versions. Hunkyard did not write that text,
// so it does not change it.
func staleInstructions(name string) error {
	content, err := os.ReadFile(name)
	if err != nil {
		return nil //nolint:nilerr // there are no instructions to report on
	}
	var lines []string
	for i, line := range strings.Split(string(content), "\n") {
		if earlierNames.MatchString(line) {
			lines = append(lines, strconv.Itoa(i+1))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return fmt.Errorf("%s (line %s) names the skill or folder of an earlier Hunkyard; the skill is now hunkyard", name, strings.Join(lines, ", "))
}

// removeStrayLock removes an empty lock file that earlier versions left
// beside a settings file.
func removeStrayLock(name string) {
	if info, err := os.Lstat(name); err == nil && info.Mode().IsRegular() && info.Size() == 0 {
		_ = os.Remove(name)
	}
}

// inNewPlace rewrites the store paths and --root options in text that point at
// where the store was.
func (s *Store) inNewPlace(text string) string {
	for _, name := range legacyStoreDirNames {
		old := regexp.MustCompile(regexp.QuoteMeta(filepath.Join(s.config.agentsRoot, name)) + `([/'"])`)
		text = old.ReplaceAllStringFunc(text, func(found string) string { return s.config.storeDir() + found[len(found)-1:] })
	}
	return s.withCurrentRoot(text)
}

// withCurrentRoot reads a command that names the default root of earlier
// versions as one that names the root. resolveConfig does the same when the
// command runs, so Codex, which trusts a hook by its exact text, keeps the
// hooks it has.
func (s *Store) withCurrentRoot(command string) string {
	return strings.ReplaceAll(command, "--root "+shellQuote(s.config.agentsRoot), "--root "+shellQuote(s.config.Root))
}

func (s *Store) updateMovedSettings(settings string) error {
	content, err := os.ReadFile(settings)
	if os.IsNotExist(err) || err == nil && s.inNewPlace(string(content)) == string(content) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.withHostSettingsLock(func() error {
		original, err := regularFile(settings)
		if err != nil {
			return fmt.Errorf("%s: %w", settings, err)
		}
		if _, err := s.backUpHostSettings(settings, original); err != nil {
			return err
		}
		return atomicReplace(settings, []byte(s.inNewPlace(string(original))))
	})
}

// crontabAccess is how the crontab is read and written; tests replace it.
var crontabAccess = struct {
	read  func() (string, error)
	write func(string) error
}{readCrontab, writeCrontab}

// updateMovedCrontab points the maintenance job at the new place. Its log
// was in the old folder, and cron does not start a job whose log it cannot
// open.
func (s *Store) updateMovedCrontab() error {
	original, err := crontabAccess.read()
	if err != nil {
		return nil //nolint:nilerr // without a crontab command there is no job to update
	}
	start, end, err := cronBlock(strings.SplitAfter(original, "\n"))
	if err != nil {
		return err
	}
	if start < 0 {
		return nil
	}
	lines := strings.SplitAfter(original, "\n")
	job := strings.Join(lines[start+1:end], "")
	updated := s.inNewPlace(job)
	if updated == job {
		return nil
	}
	rendered := strings.Join(lines[:start], "") + cronBegin + "\n" + updated + cronEnd + "\n" + strings.Join(lines[end+1:], "")
	return s.replaceCrontab(original, rendered, crontabAccess.read, crontabAccess.write)
}
