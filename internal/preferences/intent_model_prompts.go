package preferences

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// intentPromptRetention is how long a logged prompt and its label are kept.
const intentPromptRetention = 30 * 24 * time.Hour

// loggedPrompt is one prompt the intent-model arm saw, kept on this machine
// so the twice-daily job can label it and train the project's layer on it. The
// text passes the same privacy filter as captured feedback: a prompt that
// looks like it carries a secret is not logged, and links and email
// addresses are replaced.
type loggedPrompt struct {
	ID      string         `json:"id"`
	At      string         `json:"at"`
	Session string         `json:"session"` // hashed
	Host    string         `json:"host"`
	Prompt  string         `json:"prompt"`
	Reply   string         `json:"reply,omitempty"` // the end of the agent's previous reply
	Signals *promptSignals `json:"signals,omitempty"`
	// Picks are the rule IDs each prompt arm would have sent, live delivery
	// under ruleJudgeLiveArm, for the rule judge.
	Picks map[string][]string `json:"picks,omitempty"`
}

// promptLabel is the request type a labeller gave a logged prompt.
type promptLabel struct {
	ID     string `json:"id"`
	Intent string `json:"intent"`
}

// intentModelOn is whether the intent-model arm is configured.
func intentModelOn(global config.Config) bool {
	return slices.Contains(global.PreferencesPackShadow, packShadowIntentModel)
}

// intentProjectKey names a project's folder without its path.
func intentProjectKey(repo string) string { return digest(repo)[:12] }

func (s *Store) intentProjectPath(key string, parts ...string) string {
	return s.dataPath(append([]string{"intent-model", "projects", key}, parts...)...)
}

// withIntentProjectLock serializes the hook's appends and the job's rewrites
// of one project's files.
func (s *Store) withIntentProjectLock(key string, fn func() error) error {
	if err := ensureDirectory(s.intentProjectPath(key)); err != nil {
		return err
	}
	return withFileLock(s.intentProjectPath(key, ".lock"), false, fn)
}

// logIntentPrompt appends the prompt to its project's log, and records the
// project's repository the first time.
func (s *Store) logIntentPrompt(repo, session, prompt, reply string, signals *promptSignals, picks map[string][]string) {
	filtered := sanitize(prompt)
	if !filtered.Accepted || filtered.Excerpt == "" {
		return
	}
	entry := loggedPrompt{ID: randomID(), At: s.config.Clock().UTC().Format(time.RFC3339), Session: telemetry.HashSession(session), Host: s.hostKind, Prompt: filtered.Excerpt, Signals: signals, Picks: picks}
	if len(reply) > replyOfferWindow {
		reply = reply[len(reply)-replyOfferWindow:]
	}
	if filteredReply := sanitize(reply); filteredReply.Accepted {
		entry.Reply = filteredReply.Excerpt
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	key := intentProjectKey(repo)
	_ = s.withIntentProjectLock(key, func() error {
		if _, err := os.Lstat(s.intentProjectPath(key, "project.json")); os.IsNotExist(err) {
			if encoded, err := json.Marshal(intentProject{Repo: repo}); err == nil {
				_ = atomicReplace(s.intentProjectPath(key, "project.json"), append(encoded, '\n'))
			}
		}
		file, err := os.OpenFile(s.intentProjectPath(key, "prompts.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return err
		}
		_, writeErr := file.Write(append(line, '\n'))
		return errors.Join(writeErr, file.Close())
	})
}

// readJSONLines decodes each line of a JSON Lines file, skipping lines that
// do not decode. A missing file has no lines.
func readJSONLines[T any](name string) []T {
	data, err := regularFile(name)
	if err != nil {
		return nil
	}
	var out []T
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		var value T
		if json.Unmarshal(scanner.Bytes(), &value) == nil {
			out = append(out, value)
		}
	}
	return out
}

// writeJSONLines replaces a JSON Lines file with values.
func writeJSONLines[T any](name string, values []T) error {
	var out bytes.Buffer
	for _, value := range values {
		line, err := json.Marshal(value)
		if err != nil {
			return err
		}
		out.Write(append(line, '\n'))
	}
	return atomicReplace(name, out.Bytes())
}
