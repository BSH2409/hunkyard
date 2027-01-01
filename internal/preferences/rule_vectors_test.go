package preferences

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/vectors"
)

const (
	predicateRule = "Start boolean predicate method names with a verb such as has or can."
	backupRule    = "Keep fourteen days of database backups on every backup server."
)

func namingAndBackupStore(t *testing.T) *Store {
	t.Helper()
	turnLearningOn(t)
	s := testStore(t)
	s.hostKind = "claude"
	captureRule(t, s, predicateRule, "naming")
	captureRule(t, s, backupRule, "devops")
	return s
}

func TestVectorFileRoundTrips(t *testing.T) {
	entries := []vectorEntry{{key: "rule_a", tag: "t1", vector: []float32{0.5, -0.25}}, {key: "p", tag: "review", vector: []float32{1, 0}}}
	decoded, err := decodeVectorFile(encodeVectorFile(entries, 2))
	if err != nil || len(decoded) != 2 || decoded[0].key != "rule_a" || decoded[1].tag != "review" || decoded[0].vector[1] != -0.25 {
		t.Fatalf("decoded %+v, %v", decoded, err)
	}
	for _, broken := range [][]byte{nil, []byte("HYVF1\x00\x00\x00\x01\x00\x00\x00\x02\x00\x00\x00\x05\x00ab")} {
		if _, err := decodeVectorFile(broken); err == nil {
			t.Fatalf("decoded a malformed file %q", broken)
		}
	}
}

func TestRuleVectorsReuseTheCacheUntilARuleChanges(t *testing.T) {
	s := namingAndBackupStore(t)
	current, _ := s.loadCurrent()
	rules := current.Rules.rules
	first := s.ruleVectors(rules)
	data, err := os.ReadFile(s.dataPath("vectors", "rules.bin"))
	if err != nil || len(first) != len(rules) {
		t.Fatalf("cache %v, vectors %d", err, len(first))
	}
	if again := s.ruleVectors(rules); !slices.Equal(again[textField(rules[0]["id"])], first[textField(rules[0]["id"])]) {
		t.Fatal("a cached vector changed")
	}
	if unchanged, _ := os.ReadFile(s.dataPath("vectors", "rules.bin")); string(unchanged) != string(data) {
		t.Fatal("an unchanged rule set rewrote the cache")
	}
	edited := rule(cloneMap(rules[0]))
	edited["directive"] = "Keep every log line under one hundred characters."
	if changed := s.ruleVectors([]rule{edited}); slices.Equal(changed[textField(edited["id"])], first[textField(rules[0]["id"])]) {
		t.Fatal("an edited rule kept its old vector")
	}
}

func TestRuleVectorsShareOneCacheAcrossSubsets(t *testing.T) {
	s := namingAndBackupStore(t)
	current, _ := s.loadCurrent()
	rules := current.Rules.rules
	s.ruleVectors(rules[:1])
	s.ruleVectors(rules[1:])
	settled, _ := os.ReadFile(s.dataPath("vectors", "rules.bin"))
	s.ruleVectors(rules[:1])
	s.ruleVectors(rules)
	if again, _ := os.ReadFile(s.dataPath("vectors", "rules.bin")); string(again) != string(settled) {
		t.Fatal("asking for a subset already cached rewrote the cache")
	}
	entries, err := decodeVectorFile(settled)
	if err != nil || len(entries) != len(rules) {
		t.Fatalf("cache holds %d entries, want %d (%v)", len(entries), len(rules), err)
	}
}

func TestNearestSourcesReadTheMeaningOfAPrompt(t *testing.T) {
	s := namingAndBackupStore(t)
	cwd := t.TempDir()
	repo, _ := RepositoryKey(cwd)
	key := learningProjectKey(repo)
	var labels []promptLabel
	for i := range 15 {
		keepPrompt(s, repo, fmt.Sprintf("review this pull request for bugs and risky changes %d", i), nil)
		keepPrompt(s, repo, fmt.Sprintf("restart the sync workers on the production server %d", i), nil)
	}
	prompts := readJSONLines[loggedPrompt](s.learningProjectPath(key, "prompts.jsonl"))
	for _, p := range prompts {
		kind := requestOperate
		if strings.HasPrefix(p.Prompt, "review") {
			kind = requestReview
		}
		labels = append(labels, promptLabel{ID: p.ID, Kind: kind})
	}
	if err := writeJSONLines(s.learningProjectPath(key, "labels.jsonl"), labels); err != nil {
		t.Fatal(err)
	}
	s.rebuildLabelledPromptVectors(key, prompts, labels)
	if got := nearestPromptsType(s.labelledPromptVectors(key), vectors.Encode("please review the diff on this branch for bugs")); got != requestReview {
		t.Errorf("the nearest prompts are of type %q, want review", got)
	}
	promptContextIn(t, s, "s1", cwd, "rename this method so the predicate reads as a question with has or can")
	logged, ids := loggedPromptsIn(t, s, cwd), storeRuleIDs(t, s)
	if nearest := logged[len(logged)-1].Offered[sourceNearestRules]; !slices.Contains(nearest, ids[predicateRule]) || slices.Contains(nearest, ids[backupRule]) {
		t.Errorf("nearest rules %v, want only the naming rule", nearest)
	}
}
