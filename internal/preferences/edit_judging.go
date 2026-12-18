package preferences

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

const editJudgeExcerptRunes = 1500

const editJudgeInstructions = `You judge which coding rules apply to a code edit a coding agent made. For each item you get the edited files with their languages, the edited text, and numbered candidate rules.

A rule applies when it governs what this edit writes: the edited text contains or should contain the construct, pattern or wording the rule is about. A rule that is good advice in general, or only shares the file's language, does not apply. Output one JSON object per line and nothing else, listing the rules that apply, an empty list when none does:
{"id":"P001","relevant":["R1","R4"]}

# Items
`

type loggedEdit struct {
	ID      string              `json:"id"`
	At      string              `json:"at"`
	Session string              `json:"session"` // hashed
	Host    string              `json:"host"`
	Files   string              `json:"files"`
	Text    string              `json:"text"`
	Picks   map[string][]string `json:"picks"`
}

func editedFilesLabel(files []editedFile) string {
	var names []string
	for _, f := range files {
		name := f.name
		if !f.inside {
			name = filepath.Base(name)
		}
		names = append(names, fmt.Sprintf("%s (%s)", name, cmp.Or(languageOf(f.name), "unknown")))
	}
	return strings.Join(names, ", ")
}

func (s *Store) logShadowEdit(repo, session string, files []editedFile, text string, picks map[string][]string) {
	if utf8.RuneCountInString(text) > editJudgeExcerptRunes {
		text = string([]rune(text)[:editJudgeExcerptRunes])
	}
	label, excerpt := sanitize(editedFilesLabel(files)), sanitize(text)
	if !label.Accepted || !excerpt.Accepted || strings.TrimSpace(excerpt.Excerpt) == "" {
		return
	}
	entry := loggedEdit{ID: randomID(), At: s.config.Clock().UTC().Format(time.RFC3339), Session: telemetry.HashSession(session), Host: s.hostKind, Files: label.Excerpt, Text: excerpt.Excerpt, Picks: picks}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	key := intentProjectKey(repo)
	_ = s.withIntentProjectLock(key, func() error {
		file, err := os.OpenFile(s.intentProjectPath(key, "edits.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		_, writeErr := file.Write(append(line, '\n'))
		return errors.Join(writeErr, file.Close())
	})
}

func (g *intentModelGrowth) judgeEdits(ctx context.Context, key string) error {
	s := g.store
	var edits []loggedEdit
	err := s.withIntentProjectLock(key, func() error {
		all := readJSONLines[loggedEdit](s.intentProjectPath(key, "edits.jsonl"))
		cutoff := g.now.Add(-intentPromptRetention)
		edits = slices.DeleteFunc(slices.Clone(all), func(edit loggedEdit) bool {
			at, err := time.Parse(time.RFC3339, edit.At)
			return err != nil || at.Before(cutoff)
		})
		if len(edits) < len(all) {
			return writeJSONLines(s.intentProjectPath(key, "edits.jsonl"), edits)
		}
		return nil
	})
	if err != nil {
		return err
	}
	var kept []string
	for _, edit := range edits {
		kept = append(kept, edit.ID)
	}
	judged, err := g.judgeLog(ctx, s.intentProjectPath(key, "edit_rule_labels.jsonl"), kept, editJudgeInstructions, 0, func(done map[string]bool) map[string][]ruleJudgeItem {
		waiting := map[string][]ruleJudgeItem{}
		for _, edit := range edits {
			if done[edit.ID] || !slices.Contains(intentLabelHosts, edit.Host) {
				continue
			}
			context := fmt.Sprintf("Files: %s\nEdited text:\n%s\n", edit.Files, edit.Text)
			if rules := g.candidateRules(edit.Picks); len(rules) > 0 {
				waiting[edit.Host] = append(waiting[edit.Host], ruleJudgeItem{id: edit.ID, context: context, rules: rules})
			}
		}
		return waiting
	})
	g.run.Counts.EditsJudged += judged
	return err
}

func idsOf(rules []rule) []string {
	ids := []string{}
	for _, r := range rules {
		ids = append(ids, textField(r["id"]))
	}
	return ids
}
