package preferences

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

const promptRetention = 30 * 24 * time.Hour

const (
	learningDir  = "rule-learning"
	promptsFile  = "prompts.jsonl"
	labelsFile   = "labels.jsonl"
	verdictsFile = "verdicts.jsonl"
)

// Kept on this machine only. The text passes the captured-feedback privacy
// filter: a prompt that looks like it carries a secret is not logged.
type loggedPrompt struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Session string `json:"session"` // hashed
	Host    string `json:"host"`
	Prompt  string `json:"prompt"`
	Reply   string `json:"reply,omitempty"`
	Kind    string `json:"kind,omitempty"`
	// Offered are the rules offered for the prompt, by source.
	Offered  map[string][]string `json:"picks,omitempty"`
	Delivery promptDelivery      `json:"delivery"`
}

// promptDelivery is how a prompt's rules were chosen and which the agent had.
type promptDelivery struct {
	Choice string `json:"choice"`
	// InContext are the offered rules the agent then had.
	InContext []string `json:"in_context,omitempty"`
}

type promptLabel struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

func kindsByPrompt(labels []promptLabel) map[string]string {
	kinds := make(map[string]string, len(labels))
	for _, label := range labels {
		kinds[label.ID] = label.Kind
	}
	return kinds
}

func learningProjectKey(repo string) string { return digest(repo)[:12] }

func (s *Store) learningProjectKeys() []string {
	var keys []string
	entries, _ := os.ReadDir(s.dataPath(learningDir, "projects"))
	for _, entry := range entries {
		if entry.IsDir() {
			keys = append(keys, entry.Name())
		}
	}
	return keys
}

func (s *Store) learningProjectPath(key string, parts ...string) string {
	return s.dataPath(append([]string{learningDir, "projects", key}, parts...)...)
}

func (s *Store) withLearningProjectLock(key string, fn func() error) error {
	if err := ensureDirectory(s.learningProjectPath(key)); err != nil {
		return err
	}
	return withFileLock(s.learningProjectPath(key, ".lock"), false, fn)
}

// loggedExcerpt is a prompt as the log keeps it: filtered and cut short, or
// empty when it is not kept.
func loggedExcerpt(prompt string) string {
	if filtered := sanitize(prompt); filtered.Accepted {
		return filtered.Excerpt
	}
	return ""
}

// logPrompt keeps a prompt for the judge, with the rules offered for it and
// which of those the agent had once selection was sent.
func (s *Store) logPrompt(request promptRequest, session string, choice learnedChoice, selection Selection) {
	excerpt := loggedExcerpt(request.authored)
	if excerpt == "" {
		return
	}
	entry := loggedPrompt{ID: randomID(), At: s.config.Clock().UTC().Format(time.RFC3339), Session: telemetry.HashSession(session), Host: s.hostKind, Prompt: excerpt, Kind: choice.requestType, Offered: choice.offered, Delivery: promptDelivery{Choice: choice.how}}
	offered := offeredOrRestored(choice.offered)
	for _, r := range request.rules {
		id := textField(r["id"])
		if slices.Contains(offered, id) && (request.state.isPresent(r) || slices.Contains(selection.RuleIDs, id) || slices.Contains(choice.offered[restoredRules], id)) {
			entry.Delivery.InContext = append(entry.Delivery.InContext, id)
		}
	}
	if filteredReply := sanitize(replyTail(request.reply)); filteredReply.Accepted {
		entry.Reply = filteredReply.Excerpt
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	key := learningProjectKey(request.repo)
	_ = s.withLearningProjectLock(key, func() error {
		file, err := os.OpenFile(s.learningProjectPath(key, promptsFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return err
		}
		_, writeErr := file.Write(append(line, '\n'))
		return errors.Join(writeErr, file.Close())
	})
}

// readJSONLines skips the lines it cannot parse and gives no values for a file
// it cannot read.
func readJSONLines[T any](name string) []T {
	data, err := regularFile(name)
	if err != nil {
		return nil
	}
	var out []T
	for line := range bytes.Lines(data) {
		var value T
		if json.Unmarshal(line, &value) == nil {
			out = append(out, value)
		}
	}
	return out
}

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
