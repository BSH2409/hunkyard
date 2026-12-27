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

// scriptFinding is a line a script prints, "path:line: message".
var scriptFinding = regexp.MustCompile(`^(.+?):(\d+):\s*(.*)$`)

// scriptInput is the JSON a script reads on stdin.
type scriptInput struct {
	Files []scriptFile `json:"files"`
}

type scriptFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Added   []int  `json:"added"` // line numbers
}

func (s *Store) checkScriptPath(scriptDigest string) string {
	return s.dataPath("checks", scriptDigest)
}

// storeCheckScript copies source into the store and returns its digest, so
// a later change to the source does not change the check.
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

// removeUnusedCheckScripts drops the stored scripts no guard names.
func (s *Store) removeUnusedCheckScripts(guards []guard) {
	entries, _ := os.ReadDir(s.dataPath("checks"))
	for _, entry := range entries {
		if !slices.ContainsFunc(guards, func(g guard) bool { return g.Check != nil && g.Check.Script == entry.Name() }) {
			_ = os.Remove(s.checkScriptPath(entry.Name()))
		}
	}
}

// runScript gives the check's script files on stdin and reads its findings.
// Only findings on added lines count. A script that fails without printing
// one is an error, not a clean result.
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

// lastLine is where an interpreter names the error.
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
