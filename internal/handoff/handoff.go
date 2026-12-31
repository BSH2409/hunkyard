// Package handoff writes what a session was asked, answered and changed to a
// file from which the other coding agent can continue.
package handoff

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

const (
	keptFor          = 7 * 24 * time.Hour
	listedFiles      = 200
	folderNameLength = 24
	shortIDLength    = 6
)

// Changes is what Git reports for the session's folder.
type Changes struct {
	Root, Branch, Base string
	Files              []vcs.FileChange
	Problem            string
}

// EnterRepository leaves the process in the root of the folder's repository,
// because vcs works on the current directory.
func EnterRepository(folder string) Changes {
	root, err := repositoryRoot(folder)
	if err == nil {
		err = os.Chdir(root)
	}
	if err != nil {
		return Changes{Problem: "Not a Git repository."}
	}
	if base := config.LoadConfig(root).BaseBranch; base != "" {
		vcs.SetDefaultBranchOverride(base)
	}
	changes := Changes{Root: root, Branch: vcs.CurrentBranch(), Base: vcs.DefaultBaseRef()}
	changes.Files, err = vcs.ChangedFiles()
	if err != nil {
		changes.Problem = "Git could not list the changed files: " + err.Error()
	}
	return changes
}

// Write replaces an earlier handoff of the same session on the same day.
func Write(home string, session Session, changes Changes, now time.Time) (string, error) {
	folder := handoffFolder(home)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(folder, 0o700); err != nil {
		return "", err
	}
	if err := DeleteExpired(home, now); err != nil {
		return "", err
	}
	path := filepath.Join(folder, fileName(session, now))
	return path, atomicfile.Replace(path, []byte(session.document(changes)), 0o600)
}

// DeleteExpired removes the handoffs written more than a week ago.
func DeleteExpired(home string, now time.Time) error {
	entries, err := os.ReadDir(handoffFolder(home))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	problems := []error{err}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || now.Sub(info.ModTime()) < keptFor {
			continue
		}
		if err := os.Remove(filepath.Join(handoffFolder(home), entry.Name())); !errors.Is(err, fs.ErrNotExist) {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func handoffFolder(home string) string { return filepath.Join(home, ".hunkyard", "handoffs") }

var unsafeFileNameCharacters = regexp.MustCompile(`[^A-Za-z0-9._]+`)

func fileName(session Session, now time.Time) string {
	folder := unsafeFileNameCharacters.ReplaceAllString(filepath.Base(session.Folder), "-")
	folder = strings.Trim(folder[:min(len(folder), folderNameLength)], "-.")
	// The end of an ID is random; a Codex ID starts with the time.
	id := session.ID[max(0, len(session.ID)-shortIDLength):]
	return fmt.Sprintf("%s-%s-%s.md", cmp.Or(folder, "folder"), now.Format("0102"), id)
}

func (s Session) document(changes Changes) string {
	var text strings.Builder
	fmt.Fprintf(&text, "# Handoff from %s\n\n", s.Host.Name())
	text.WriteString("Continue the work below. Hunkyard copied the messages from the session, and no model summarised them. Check the files before you rely on what a message says.\n\n")
	fmt.Fprintf(&text, "- Session: %s `%s`\n- Folder: `%s`\n", s.Host.Name(), s.ID, s.Folder)
	if changes.Root != "" {
		fmt.Fprintf(&text, "- Branch: `%s`\n- Base: `%s`\n", cmp.Or(changes.Branch, "no commits yet"), changes.Base)
	}

	text.WriteString("\n## Original request\n\n")
	if s.isRequestMissing {
		text.WriteString("The session was compacted and its file no longer holds the original request. This is the oldest message in it.\n\n")
	}
	writeQuote(&text, s.request)
	s.later.write(&text, "Later messages from the user")
	s.replies.write(&text, "Latest messages from the agent")

	text.WriteString("## Changed files\n\n")
	if changes.Problem != "" {
		text.WriteString(changes.Problem + "\n")
		return text.String()
	}
	if len(changes.Files) == 0 {
		text.WriteString("None.\n")
		return text.String()
	}
	fmt.Fprintf(&text, "Committed on the branch or not, relative to `%s`:\n\n", changes.Root)
	for _, file := range changes.Files[:min(len(changes.Files), listedFiles)] {
		fmt.Fprintf(&text, "- %s `%s`\n", file.Status, file.Path)
	}
	if more := len(changes.Files) - listedFiles; more > 0 {
		fmt.Fprintf(&text, "\n[%d more files left out]\n", more)
	}
	return text.String()
}

func (m messages) write(text *strings.Builder, title string) {
	if len(m.texts) == 0 {
		return
	}
	fmt.Fprintf(text, "## %s, oldest first\n\n", title)
	if m.omitted > 0 {
		fmt.Fprintf(text, "[%d earlier messages left out]\n\n", m.omitted)
	}
	for i, message := range m.texts {
		if i > 0 {
			text.WriteString("---\n\n")
		}
		writeQuote(text, message)
	}
}

// writeQuote keeps headings inside a message apart from those of the file.
func writeQuote(text *strings.Builder, message string) {
	for line := range strings.Lines(message + "\n") {
		text.WriteString(strings.TrimRight("> "+line, " \r\n") + "\n")
	}
	text.WriteString("\n")
}

// StartCommand is what the user runs to continue in the target host. An empty
// folder leaves out the step into it.
func StartCommand(home string, target tools.Host, folder, file string) string {
	return startCommand(runtime.GOOS, home, target, folder, file)
}

func startCommand(goos, home string, target tools.Host, folder, file string) string {
	if goos == "windows" {
		command := string(target) + " " + powershellQuote("Continue from "+file)
		if folder != "" {
			command = "cd " + powershellQuote(folder) + "; " + command
		}
		return command
	}
	if inHome, isInHome := strings.CutPrefix(file, home+"/"); isInHome {
		file = "~/" + inHome
	}
	command := string(target) + " " + shellQuote("Continue from "+file)
	if folder != "" {
		command = "cd " + shellPath(home, folder) + " && " + command
	}
	return command
}

func powershellQuote(text string) string { return "'" + strings.ReplaceAll(text, "'", "''") + "'" }

func shellQuote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

var plainPath = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

// shellPath leaves ~ outside the quotes, where the shell expands it.
func shellPath(home, path string) string {
	if path == home {
		return "~"
	}
	prefix := ""
	if inHome, isInHome := strings.CutPrefix(path, home+"/"); isInHome {
		prefix, path = "~/", inHome
	}
	if plainPath.MatchString(path) {
		return prefix + path
	}
	return prefix + shellQuote(path)
}
