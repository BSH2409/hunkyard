package preferences

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type deliveryReplay struct {
	ClassicTotalTokens int `json:"classic_total_tokens"`
	Rules              []struct {
		Directive string   `json:"directive"`
		Surfaces  []string `json:"surfaces"`
	} `json:"rules"`
	Steps []struct {
		Event    string `json:"event"`
		Source   string `json:"source"`
		Prompt   string `json:"prompt"`
		FilePath string `json:"file_path"`
	} `json:"steps"`
}

func loadDeliveryReplay(t *testing.T) deliveryReplay {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "delivery_replay.json"))
	if err != nil {
		t.Fatal(err)
	}
	var replay deliveryReplay
	if err := json.Unmarshal(data, &replay); err != nil {
		t.Fatal(err)
	}
	return replay
}

// replayDelivery runs the recorded hook sequence in one mode and returns
// the context each step emitted.
func replayDelivery(t *testing.T, replay deliveryReplay, mode string) (*Store, []string) {
	t.Helper()
	t.Setenv("HUNKYARD_PREFERENCES_DELIVERY", mode)
	s := testStore(t)
	captureCoreRule(t, s)
	for _, r := range replay.Rules {
		captureRule(t, s, r.Directive, r.Surfaces...)
	}
	cwd := t.TempDir()
	var emitted []string
	for _, step := range replay.Steps {
		payload := map[string]any{"session_id": "s1", "cwd": cwd}
		switch step.Event {
		case "SessionStart":
			payload["source"] = step.Source
		case "UserPromptSubmit":
			payload["prompt"] = step.Prompt
		case "PreToolUse":
			payload["tool_name"], payload["tool_input"] = "Edit", map[string]any{"file_path": step.FilePath}
		}
		response := hookResponse(t, s, step.Event, payload)
		emitted = append(emitted, textField(record(response["hookSpecificOutput"])["additionalContext"]))
	}
	return s, emitted
}

func totalTokens(emitted []string) int {
	total := 0
	for _, text := range emitted {
		if text != "" {
			total += estimatedTokens(text)
		}
	}
	return total
}

func TestDeliveryReplay(t *testing.T) {
	replay := loadDeliveryReplay(t)
	_, classic := replayDelivery(t, replay, "classic")
	_, ranked := replayDelivery(t, replay, "ranked")

	classicTotal, rankedTotal := totalTokens(classic), totalTokens(ranked)
	t.Logf("classic %d tokens, ranked %d tokens", classicTotal, rankedTotal)
	if classicTotal != replay.ClassicTotalTokens {
		t.Fatalf("classic emitted %d tokens, the recorded release emits %d: classic output must not change", classicTotal, replay.ClassicTotalTokens)
	}
	if rankedTotal*2 >= classicTotal {
		t.Fatalf("ranked emitted %d tokens, want under half of classic's %d", rankedTotal, classicTotal)
	}

	compactStep := -1
	for i, step := range replay.Steps {
		if step.Source == "compact" {
			compactStep = i
		}
	}
	directives := []string{"Apply naming-analyzer when writing code."}
	for _, r := range replay.Rules {
		directives = append(directives, r.Directive)
	}
	for _, directive := range directives {
		before, after := 0, 0
		for i, text := range ranked {
			if i < compactStep {
				before += strings.Count(text, directive)
			} else {
				after += strings.Count(text, directive)
			}
		}
		if before > 1 || after > 1 {
			t.Errorf("ranked sent %q %d times before and %d times after the compaction", directive, before, after)
		}
	}
	afterCompaction := ranked[compactStep]
	if !strings.Contains(afterCompaction, "naming-analyzer") || !strings.Contains(afterCompaction, "multiple lines") {
		t.Fatalf("compaction must re-send the core rule and the most recent rule: %q", afterCompaction)
	}
}

func TestSidecarFreeStoreUnchanged(t *testing.T) {
	s, _ := replayDelivery(t, loadDeliveryReplay(t), "ranked")
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		t.Fatalf("store unreadable after a ranked session: %v", err)
	}
	dir := s.dataPath("generations", current.ID)
	entries := 0
	err = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && entry.Name() != "manifest.json" {
			entries++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if listed := len(record(current.Manifest["files"])); listed == 0 || entries != listed {
		t.Fatalf("generation holds %d files, its manifest lists %d", entries, listed)
	}
}
