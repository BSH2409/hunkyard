package handoff

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

// Session is a conversation to hand off, with the messages its file holds.
type Session struct {
	Host   tools.Host
	ID     string
	Folder string
	transcript
}

type sessionFile struct {
	host     tools.Host
	path     string
	modified time.Time
}

func (f sessionFile) id() string {
	name := strings.TrimSuffix(filepath.Base(f.path), ".jsonl")
	if f.host == tools.Codex {
		return codexFilePrefix.ReplaceAllString(name, "")
	}
	return name
}

var (
	sessionID       = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	codexFilePrefix = regexp.MustCompile(`^rollout-\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d-`)
)

func Find(home, id string) (Session, error) {
	if !sessionID.MatchString(id) {
		return Session{}, fmt.Errorf("%q is not a session ID", id)
	}
	files := slices.DeleteFunc(append(claudeFiles(home, "*"), codexFiles(home)...), func(file sessionFile) bool { return file.id() != id })
	if len(files) == 0 {
		return Session{}, fmt.Errorf("no Claude Code or Codex session %s on this machine", id)
	}
	newestFirst(files)
	session, err := files[0].read()
	if err == nil && session.request == "" {
		err = fmt.Errorf("session %s has no request to hand off", id)
	}
	return session, err
}

// Newest passes over sessions that a program or another agent started.
func Newest(home, folder string) (Session, error) {
	folders := []string{folder}
	if resolved, err := filepath.EvalSymlinks(folder); err == nil && resolved != folder {
		folders = append(folders, resolved)
	}
	files := codexFiles(home)
	for _, one := range folders {
		files = append(files, claudeFiles(home, claudeProjectPattern(one))...)
	}
	newestFirst(files)
	for _, file := range files {
		startedIn, isInteractive := file.readOpening()
		if !isInteractive || !slices.Contains(folders, startedIn) {
			continue
		}
		if session, err := file.read(); err != nil || session.request != "" {
			return session, err
		}
	}
	return Session{}, fmt.Errorf("no Claude Code or Codex session in %s", folder)
}

func newestFirst(files []sessionFile) {
	slices.SortFunc(files, func(a, b sessionFile) int { return b.modified.Compare(a.modified) })
}

func claudeFiles(home, project string) []sessionFile {
	var files []sessionFile
	for _, profile := range preferences.ClaudeProfiles(home) {
		projects, _ := fs.Glob(os.DirFS(filepath.Join(profile, "projects")), project)
		for _, name := range projects {
			folder := filepath.Join(profile, "projects", name)
			entries, _ := os.ReadDir(folder)
			for _, entry := range entries {
				files = appendSessionFile(files, tools.Claude, filepath.Join(folder, entry.Name()), entry)
			}
		}
	}
	return files
}

const longestClaudeProject = 200

// claudeProjectPattern is a pattern for the name Claude Code gives a folder's sessions.
// Different folders can share a name, and a long one ends in a hash.
func claudeProjectPattern(folder string) string {
	name := []byte{}
	for _, unit := range utf16.Encode([]rune(folder)) {
		character := byte('-')
		if unit < 128 && (unit >= '0' && unit <= '9' || unit|0x20 >= 'a' && unit|0x20 <= 'z') {
			character = byte(unit)
		}
		name = append(name, character)
	}
	if len(name) > longestClaudeProject {
		return string(name[:longestClaudeProject]) + "*"
	}
	return string(name)
}

func codexFiles(home string) []sessionFile {
	var files []sessionFile
	root := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if root == "" {
		root = filepath.Join(home, ".codex")
	}
	_ = filepath.WalkDir(filepath.Join(root, "sessions"), func(path string, entry fs.DirEntry, err error) error {
		if err == nil {
			files = appendSessionFile(files, tools.Codex, path, entry)
		}
		return nil
	})
	return files
}

func appendSessionFile(files []sessionFile, host tools.Host, path string, entry fs.DirEntry) []sessionFile {
	if !entry.Type().IsRegular() || filepath.Ext(path) != ".jsonl" {
		return files
	}
	info, err := entry.Info()
	if err != nil {
		return files
	}
	return append(files, sessionFile{host, path, info.ModTime()})
}

// readOpening reads only as far as the first line that names the session's folder.
func (f sessionFile) readOpening() (folder string, isInteractive bool) {
	file, err := os.Open(f.path)
	if err != nil {
		return "", false
	}
	defer file.Close()
	_ = eachLine(file, 64<<10, longestLine, func(line []byte) bool {
		if f.host == tools.Codex {
			var entry codexEntry
			if decode(line, &entry) && entry.Type == "session_meta" {
				source := string(entry.Payload.Source)
				folder, isInteractive = entry.Payload.Cwd, source != `"exec"` && !strings.HasPrefix(source, "{")
			}
			return false
		}
		var entry claudeEntry
		if decode(line, &entry) {
			folder, isInteractive = entry.Cwd, !strings.HasPrefix(entry.Entrypoint, "sdk-")
		}
		return folder == ""
	})
	return folder, isInteractive
}

func (f sessionFile) read() (Session, error) {
	read, err := readTranscript(f.host, f.path)
	if err != nil {
		return Session{}, err
	}
	return Session{Host: f.host, ID: f.id(), Folder: workFolder(read.firstFolder, read.latestFolder), transcript: read}, nil
}

// workFolder follows a session into another worktree, but not into a subfolder.
func workFolder(first, latest string) string {
	if first == latest {
		return first
	}
	root, err := repositoryRoot(latest)
	if err != nil {
		return first
	}
	if firstRoot, err := repositoryRoot(first); err == nil && firstRoot == root {
		return first
	}
	return root
}

func repositoryRoot(folder string) (string, error) {
	root, err := vcs.RunGitInDir(folder, "rev-parse", "--show-toplevel")
	return filepath.FromSlash(strings.TrimRight(root, "\r\n")), err
}
