package preferences

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxCheckScript = 64 * 1024

var checkScriptTimeout = 10 * time.Second

var scriptFinding = regexp.MustCompile(`^(.+?):(\d+):\s*(.*)$`)

type scriptInput struct {
	Files []scriptFile `json:"files"`
}

type scriptFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Added   []int  `json:"added"`
}

func (s *Store) checkScriptPath(scriptDigest string) string {
	return s.dataPath("checks", scriptDigest)
}

// The source is copied into the store, so a later change to it does not change
// the check.
func (s *Store) storeCheckScript(source string) (string, error) {
	script, err := os.ReadFile(source)
	if err != nil {
		return "", err
	}
	if len(script) > maxCheckScript || !bytes.HasPrefix(script, []byte("#!")) {
		return "", fmt.Errorf("a check script is at most %d KiB and starts with a #! line naming its interpreter", maxCheckScript/1024)
	}
	scriptDigest := digest(string(script))
	name := s.checkScriptPath(scriptDigest)
	if err := ensureDirectory(filepath.Dir(name)); err != nil {
		return "", err
	}
	if err := atomicReplace(name, script); err != nil {
		return "", err
	}
	return scriptDigest, os.Chmod(name, 0700)
}

func (s *Store) removeUnusedCheckScripts(guards []guard) {
	entries, _ := os.ReadDir(s.dataPath("checks"))
	for _, entry := range entries {
		if !slices.ContainsFunc(guards, func(g guard) bool { return g.Check != nil && g.Check.Script == entry.Name() }) {
			_ = os.Remove(s.checkScriptPath(entry.Name()))
		}
	}
}

// A script that fails without printing a finding is an error, not a clean
// result.
func (s *Store) runScript(c DiffCheck, files []ChangedFile) ([]lineFinding, error) {
	name := s.checkScriptPath(c.Script)
	script, err := regularFile(name)
	if err != nil {
		return nil, fmt.Errorf("the script of check %s is missing", c.Name)
	}
	if digest(string(script)) != c.Script {
		return nil, fmt.Errorf("the script of check %s changed after it was added", c.Name)
	}
	input, added := scriptInput{}, map[string]AddedLine{}
	for _, file := range files {
		numbers := make([]int, len(file.Added))
		for i, line := range file.Added {
			numbers[i] = line.Number
			added[line.Path+":"+strconv.Itoa(line.Number)] = line
		}
		input.Files = append(input.Files, scriptFile{Path: file.Path, Content: file.Content, Added: numbers})
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkScriptTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	command := exec.CommandContext(ctx, name)
	command.Dir, command.Env = filepath.Dir(name), checkScriptEnv()
	command.Stdin, command.Stdout, command.Stderr = bytes.NewReader(encoded), &stdout, &stderr
	command.WaitDelay = time.Second
	runErr := command.Run()
	var findings []lineFinding
	reported := false
	for _, printed := range strings.Split(stdout.String(), "\n") {
		match := scriptFinding.FindStringSubmatch(strings.TrimSpace(printed))
		if match == nil {
			continue
		}
		reported = true
		if line, ok := added[match[1]+":"+match[2]]; ok {
			findings = append(findings, lineFinding{line: line, message: truncate(cmp.Or(match[3], c.Message), maxCheckMessage)})
		}
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("check %s took longer than %s", c.Name, checkScriptTimeout)
	case runErr != nil && !reported:
		return nil, fmt.Errorf("check %s failed: %s", c.Name, truncate(cmp.Or(lastLine(stderr.String()), runErr.Error()), 300))
	}
	return findings, nil
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// checkScriptEnv leaves out the agent's environment, which can hold secrets
// a check has no use for.
func checkScriptEnv() []string {
	env := []string{}
	for _, name := range []string{"PATH", "HOME", "LANG", "LC_ALL", "TMPDIR"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}
