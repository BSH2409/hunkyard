package preferences

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// editJudgeExcerptRunes bounds how much of an edit the judge reads.
const editJudgeExcerptRunes = 1500

const editJudgeInstructions = `You judge which coding rules apply to a code edit a coding agent made. For each item you get the file path, its language, the edited text, and numbered candidate rules.

A rule applies when it governs what this edit writes: the edited text contains or should contain the construct, pattern or wording the rule is about. A rule that is good advice in general, or only shares the file's language, does not apply. Output one JSON object per line and nothing else, listing the rules that apply, an empty list when none does:
{"id":"P001","relevant":["R1","R4"]}

# Items
`

// loggedEdit is an edit and the rules each edit-time arm picked for it.
// Kept on this machine only; the text passes the captured-feedback
// privacy filter.
type loggedEdit struct {
	ID       string              `json:"id"`
	At       string              `json:"at"`
	Session  string              `json:"session"` // hashed
	Host     string              `json:"host"`
	Path     string              `json:"path"`
	Language string              `json:"language"`
	Text     string              `json:"text"`
	Picks    map[string][]string `json:"picks"`
}

func (s *Store) logShadowEdit(repo, session, path, language, text string, picks map[string][]string) {
	if utf8.RuneCountInString(text) > editJudgeExcerptRunes {
		text = string([]rune(text)[:editJudgeExcerptRunes])
	}
	filtered := sanitize(text)
	if !filtered.Accepted || strings.TrimSpace(filtered.Excerpt) == "" {
		return
	}
	entry := loggedEdit{ID: randomID(), At: s.config.Clock().UTC().Format(time.RFC3339), Session: telemetry.HashSession(session), Host: s.hostKind, Path: path, Language: language, Text: filtered.Excerpt, Picks: picks}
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

// judgeEdits drops edits past the prompt retention, then judges the
// candidate rules of each edit not yet judged, within the run's judge
// budget.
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
	if err != nil || len(edits) == 0 {
		return err
	}
	kept := map[string]bool{}
	for _, edit := range edits {
		kept[edit.ID] = true
	}
	var judgements []ruleJudgement
	judged := map[string]bool{}
	for _, j := range readJSONLines[ruleJudgement](s.intentProjectPath(key, "edit_rule_labels.jsonl")) {
		if kept[j.ID] && !judged[j.ID] {
			judgements, judged[j.ID] = append(judgements, j), true
		}
	}
	waiting, byID := g.editJudgeItems(edits, judged)
	for _, host := range intentLabelHosts {
		items := waiting[host]
		for start := 0; start < len(items) && g.judges[host] && g.judgeLeft > 0; start += ruleJudgeBatch {
			batch := items[start:min(start+ruleJudgeBatch, len(items), start+g.judgeLeft)]
			got, class := g.judgeBatch(ctx, host, batch, editJudgePrompt(batch, byID))
			g.run.Counts.EditsJudged += len(got)
			judgements = append(judgements, got...)
			if class != "" {
				g.judges[host], g.run.Outcome, g.run.ErrorClass = false, "failed", class
			}
		}
	}
	if len(judgements) == 0 {
		return nil
	}
	return writeJSONLines(s.intentProjectPath(key, "edit_rule_labels.jsonl"), judgements)
}

// editJudgeItems groups the unjudged edits by host with their candidate
// rules, the union of every arm's picks.
func (g *intentModelGrowth) editJudgeItems(edits []loggedEdit, judged map[string]bool) (map[string][]ruleJudgeItem, map[string]loggedEdit) {
	waiting, byID := map[string][]ruleJudgeItem{}, map[string]loggedEdit{}
	for _, edit := range edits {
		if judged[edit.ID] || !slices.Contains(intentLabelHosts, edit.Host) {
			continue
		}
		var ids []string
		for _, picked := range edit.Picks {
			ids = append(ids, picked...)
		}
		slices.Sort(ids)
		var rules []rule
		for _, id := range slices.Compact(ids) {
			if r, ok := g.ruleByID()[id]; ok && strings.TrimSpace(textField(r["directive"])) != "" {
				rules = append(rules, r)
			}
		}
		if len(rules) > 0 {
			waiting[edit.Host] = append(waiting[edit.Host], ruleJudgeItem{prompt: loggedPrompt{ID: edit.ID}, rules: rules})
			byID[edit.ID] = edit
		}
	}
	return waiting, byID
}

func editJudgePrompt(batch []ruleJudgeItem, edits map[string]loggedEdit) []byte {
	var text strings.Builder
	text.WriteString(editJudgeInstructions)
	for i, item := range batch {
		edit := edits[item.prompt.ID]
		fmt.Fprintf(&text, "\n=== P%03d\nFile: %s (%s)\nEdited text:\n%s\nRules:\n", i+1, edit.Path, cmp.Or(edit.Language, "unknown"), edit.Text)
		for n, r := range item.rules {
			fmt.Fprintf(&text, "R%d. %s\n", n+1, strings.Join(strings.Fields(textField(r["directive"])), " "))
		}
	}
	return []byte(text.String())
}

func idsOf(rules []rule) []string {
	ids := []string{}
	for _, r := range rules {
		ids = append(ids, textField(r["id"]))
	}
	return ids
}
