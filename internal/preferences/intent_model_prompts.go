package preferences

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

const intentPromptRetention = 30 * 24 * time.Hour

// Kept on this machine only. The text passes the captured-feedback privacy
// filter: a prompt that looks like it carries a secret is not logged.
type loggedPrompt struct {
	ID      string              `json:"id"`
	At      string              `json:"at"`
	Session string              `json:"session"` // hashed
	Host    string              `json:"host"`
	Prompt  string              `json:"prompt"`
	Reply   string              `json:"reply,omitempty"`
	Kind    string              `json:"kind,omitempty"`
	Signals *promptSignals      `json:"signals,omitempty"`
	Picks   map[string][]string `json:"picks,omitempty"`
	// Delivery is nil on prompts logged before it was kept.
	Delivery *promptDelivery `json:"delivery,omitempty"`
	// PackState fingerprints the installed packs when the prompt was
	// logged, and OutOfReach names those whose reach left the prompt out.
	PackState  string   `json:"pack_state,omitempty"`
	OutOfReach []string `json:"out_of_reach,omitempty"`
	// Set only on the prompts chosen for topic demand sampling.
	TopicScope *topicScope `json:"topic_scope,omitempty"`
}

type promptLabel struct {
	ID     string `json:"id"`
	Intent string `json:"intent"`
}

func intentModelOn(global config.Config) bool {
	return global.PreferencesRuleLearning || slices.Contains(global.PreferencesPackShadow, packShadowIntentModel)
}

func intentProjectKey(repo string) string { return digest(repo)[:12] }

func (s *Store) intentProjectPath(key string, parts ...string) string {
	return s.dataPath(append([]string{"intent-model", "projects", key}, parts...)...)
}

func (s *Store) withIntentProjectLock(key string, fn func() error) error {
	if err := ensureDirectory(s.intentProjectPath(key)); err != nil {
		return err
	}
	return withFileLock(s.intentProjectPath(key, ".lock"), false, fn)
}

// loggedExcerpt is a prompt as the log keeps it: filtered and cut short, or
// empty when it is not kept.
func loggedExcerpt(prompt string) string {
	if filtered := sanitize(prompt); filtered.Accepted {
		return filtered.Excerpt
	}
	return ""
}

func (s *Store) logIntentPrompt(repo, cwd, session, prompt, reply, kind string, signals *promptSignals, picks map[string][]string, delivery *promptDelivery) {
	excerpt := loggedExcerpt(prompt)
	if excerpt == "" {
		return
	}
	registry := s.loadPackRegistry()
	place := sync.OnceValue(func() workingPlace { return s.workingPlace(cwd) })
	entry := loggedPrompt{ID: randomID(), At: s.config.Clock().UTC().Format(time.RFC3339), Session: telemetry.HashSession(session), Host: s.hostKind, Prompt: excerpt, Kind: kind, Signals: signals, Picks: picks, Delivery: delivery, PackState: registry.state()}
	for _, name := range slices.Sorted(maps.Keys(registry.Packs)) {
		if registry.Packs[name].packScopeBlock(repo, place) == "outside_reach" {
			entry.OutOfReach = append(entry.OutOfReach, name)
		}
	}
	if topicDemandChosen(entry.ID) {
		entry.TopicScope = &topicScope{Topics: registry.promptTopicsInScope(repo, place)}
	}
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

func readJSONLines[T any](name string) []T {
	values, _ := loadJSONLines[T](name)
	return values
}

// loadJSONLines skips the lines it cannot parse; a missing file holds no
// values and any other read error is returned.
func loadJSONLines[T any](name string) ([]T, error) {
	data, err := regularFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []T
	for line := range bytes.Lines(data) {
		var value T
		if json.Unmarshal(line, &value) == nil {
			out = append(out, value)
		}
	}
	return out, nil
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
