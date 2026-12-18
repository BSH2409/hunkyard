package preferences

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func topicRunner(calls *[]string) maintenanceRunner {
	return func(_ context.Context, _ []string, _ []string, _ string, stdin []byte) ([]byte, error) {
		text := string(stdin)
		var out strings.Builder
		for i := 1; i <= strings.Count(text, "\n=== P"); i++ {
			switch {
			case !strings.Contains(text, "# Topics"):
				fmt.Fprintf(&out, `{"id":"P%03d","intent":"investigate"}`+"\n", i)
			case i == 1:
				fmt.Fprintf(&out, `{"id":"P%03d","topics":["shared-investigation/evidence"]}`+"\n", i)
			case i == 2:
				fmt.Fprintf(&out, `{"id":"P%03d","topics":["shared-investigation/made-up"]}`+"\n", i)
			default:
				fmt.Fprintf(&out, `{"id":"P%03d","topics":[]}`+"\n", i)
			}
		}
		if strings.Contains(text, "# Topics") {
			*calls = append(*calls, text)
		}
		return []byte(out.String()), nil
	}
}

func TestTopicDemandSamplesPromptsAgainstPackTopics(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	fakeLookPath(t, "claude")
	s := testStore(t)
	s.hostKind = "claude"
	now := movableClock(s, halfDayStart)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "investigation", map[string]string{
		"evidence": "---\nsurface: reviews\ntier: prompt\n---\n- [inspect-run-evidence] Read the run's logs before proposing a cause when diagnosing a failure.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		s.logIntentPrompt("/work/shop", "session", fmt.Sprintf("why did the nightly import fail %d", i), "", "", nil, map[string][]string{ruleJudgeLiveArm: nil})
	}
	s.logIntentPrompt("/work/shop", "session", "a prompt logged before picks were", "", "", nil, nil)
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
	var calls []string
	s.runIntentModelJob(context.Background(), global, true, topicRunner(&calls))
	key := intentProjectKey("/work/shop")
	path := s.intentProjectPath(key, "topic_labels.jsonl")
	labels := readJSONLines[topicDemand](path)
	if len(calls) != 1 || strings.Count(calls[0], "\n=== P") != topicDemandSample || !strings.Contains(calls[0], "- shared-investigation: evidence\n") {
		t.Fatalf("topic calls %q", calls)
	}
	if len(labels) != topicDemandSample-1 || s.lastIntentModelRun().Counts.TopicsSampled != topicDemandSample-1 {
		t.Fatalf("labels %+v, counts %+v", labels, s.lastIntentModelRun().Counts)
	}
	needed := 0
	for _, label := range labels {
		if len(label.Topics) == 1 && label.Topics[0] == "shared-investigation/evidence" {
			needed++
		}
	}
	if needed != 1 {
		t.Fatalf("labels %+v", labels)
	}
	*now = now.Add(12 * time.Hour)
	s.runIntentModelJob(context.Background(), global, true, topicRunner(&calls))
	if again := readJSONLines[topicDemand](path); len(again) != 8-1 {
		t.Fatalf("after a second run %d prompts sampled, want 7", len(again))
	}
	*now = now.Add(intentPromptRetention + time.Hour)
	s.runIntentModelJob(context.Background(), global, true, topicRunner(&calls))
	if data, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(data)) != "" {
		t.Fatalf("verdicts for pruned prompts = %q (%v)", data, err)
	}
}
