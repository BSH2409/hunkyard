package feedback

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
)

func sampleBatch() Batch {
	return Batch{Version: 1, ReviewID: "012345abcdef", SnapshotID: "snapshot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Round: 1, Disposition: "comment", Comments: []Comment{{ID: "human-1", Body: "Prefer clear Go names", Path: "main.go", StartLine: 1, EndLine: 1}}}
}

func TestPublishDurableReplayAndRevisions(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	input := sampleBatch()
	first, err := store.Publish("request-one", input)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	batches, err := reopened.Pending()
	if err != nil || len(batches) != 1 || batches[0].ID != first.ID || batches[0].Comments[0].Revision != 1 {
		t.Fatalf("pending: %#v %v", batches, err)
	}
	replay, err := reopened.Publish("request-one", input)
	if err != nil || replay.ID != first.ID {
		t.Fatalf("replay: %v", err)
	}
	input.Comments[0].Body = "Prefer shorter Go names"
	if _, err := store.Publish("request-one", input); err == nil {
		t.Fatal("changed replay accepted")
	}
	second, err := store.Publish("request-two", input)
	if err != nil || second.Comments[0].Revision != 2 {
		t.Fatalf("edited revision: %#v %v", second, err)
	}
	if err := store.transaction(func(state *journal) error {
		state.Preferences = map[string]preferenceCheckpoint{checkpointKey(first.ID, first.Comments[0]): {DecisionHash: digest("ignored"), Outcome: PreferenceOutcome{CommentID: first.Comments[0].ID, Revision: 1, Status: "ignored"}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Ack(first.ID); err != nil {
		t.Fatal(err)
	}
	pending, err := store.Pending()
	if err != nil || len(pending) != 1 || pending[0].ID != second.ID {
		t.Fatalf("ack: %#v %v", pending, err)
	}
	unchanged, err := store.Publish("request-three", input)
	if err != nil || len(unchanged.Comments) != 0 {
		t.Fatalf("unchanged human revision repeated: %#v %v", unchanged, err)
	}
}

func TestJournalReadsAcknowledgedLegacyBatch(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const snapshotID = "snapshot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const legacy = `{"version":1,"publications":[{
		"request_id":"legacy",
		"input_hash":"52f60f489852b54f6b7d7f495ec6101ca57fb5fabac0d65e4b48f6ed45778e89",
		"batch":{"version":1,
			"id":"batch_2463d41fcd1c7990114a7e037f022d1b005bfd01f5ce900d59d1c734314e3a23",
			"review_id":"012345abcdef","snapshot_id":"` + snapshotID + `",
			"round":1,"disposition":"approve","summary":"","comments":[],"skill_ids":[]},
		"acked":true,"seen":{}
	}]}`
	if err := os.WriteFile(filepath.Join(store.root, "state.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	if published, err := store.HasPublications(); err != nil || !published {
		t.Fatalf("HasPublications: %v, %v", published, err)
	}
	if disposition, pending, err := store.LatestDisposition(); err != nil || disposition != "approve" || pending != 0 {
		t.Fatalf("LatestDisposition: %q, %d, %v", disposition, pending, err)
	}
	if id, err := store.LatestSnapshotID(); err != nil || id != snapshotID {
		t.Fatalf("LatestSnapshotID: %q, %v", id, err)
	}
	if batches, err := store.Pending(); err != nil || len(batches) != 0 {
		t.Fatalf("Pending: %v, %v", batches, err)
	}
}

func TestPendingDuringPublication(t *testing.T) {
	dir := t.TempDir()
	writer, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	const rounds = 10
	var publish sync.WaitGroup
	publish.Go(func() {
		for round := 1; round <= rounds; round++ {
			batch := sampleBatch()
			batch.Round = round
			if _, err := writer.Publish(strconv.Itoa(round), batch); err != nil {
				t.Error(err)
				return
			}
		}
	})
	defer publish.Wait()

	lastCount := 0
	for range rounds {
		batches, err := reader.Pending()
		if err != nil || len(batches) < lastCount || len(batches) > rounds {
			t.Fatalf("Pending: %d batches after seeing %d, %v", len(batches), lastCount, err)
		}
		for i, batch := range batches {
			if batch.Round != i+1 {
				t.Fatalf("Pending batch %d has round %d, want %d", i, batch.Round, i+1)
			}
		}
		lastCount = len(batches)
	}
	publish.Wait()
	if batches, err := reader.Pending(); err != nil || len(batches) != rounds {
		t.Fatalf("Pending after publication: %d batches, %v", len(batches), err)
	}
}

func TestFeedbackTamperFailsClosed(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish("request", sampleBatch()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "feedback", "state.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"version":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pending(); err == nil {
		t.Fatal("corrupt journal accepted")
	}
}

func TestFeedbackRejectsUnknownPreferenceCheckpoint(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish("request", sampleBatch()); err != nil {
		t.Fatal(err)
	}
	state, err := store.read()
	if err != nil {
		t.Fatal(err)
	}
	state.Preferences = map[string]preferenceCheckpoint{"forged": {DecisionHash: digest("forged"), Outcome: PreferenceOutcome{CommentID: "unknown", Revision: 1, Status: "captured"}}}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.ReplaceDurably(filepath.Join(store.root, "state.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pending(); err == nil {
		t.Fatal("checkpoint for unknown human evidence accepted")
	}
}

func TestPublishReanchoringIsNotHumanRevision(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	input := sampleBatch()
	if _, err := store.Publish("original", input); err != nil {
		t.Fatal(err)
	}
	input.Round = 2
	input.Comments[0].Path = "renamed.go"
	input.Comments[0].StartLine = 10
	input.Comments[0].EndLine = 10
	input.Comments[0].ViewID = "next-view"
	input.Comments[0].ContentID = "next-content"
	batch, err := store.Publish("reanchored", input)
	if err != nil || len(batch.Comments) != 0 {
		t.Fatalf("automatic anchor change counted as human feedback: %#v %v", batch, err)
	}
}

func TestPublishRedeliversReanchoredPin(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	input := sampleBatch()
	input.Comments[0].Path = ""
	pin := &PinContext{Route: "/settings", Selector: "#old"}
	input.Comments[0].Pin = pin
	if _, err := store.Publish("original", input); err != nil {
		t.Fatal(err)
	}

	for _, change := range []struct {
		requestID string
		route     string
		selector  string
		variant   string
	}{
		{"new-selector", "/settings", "#new", ""},
		{"new-route", "/billing", "#new", ""},
		{"new-variant", "/billing", "#new", "?tab=card#details"},
	} {
		pin.Route, pin.Selector, pin.RouteVariant = change.route, change.selector, change.variant
		batch, err := store.Publish(change.requestID, input)
		if err != nil || len(batch.Comments) != 1 {
			t.Fatalf("%s: want one redelivered pin, got %v (%v)", change.requestID, batch.Comments, err)
		}
		comment := batch.Comments[0]
		if comment.Revision != 1 || comment.Pin == nil ||
			comment.Pin.Route != change.route || comment.Pin.Selector != change.selector ||
			comment.Pin.RouteVariant != change.variant {
			t.Fatalf("%s: want the new pin location at revision 1, got %+v", change.requestID, comment)
		}
	}

	pin.Viewport.Width = 390
	batch, err := store.Publish("same-location", input)
	if err != nil || len(batch.Comments) != 0 {
		t.Fatalf("same location delivered again: %v (%v)", batch.Comments, err)
	}
}

func TestPublishRedeliversChangedReviewState(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	input := sampleBatch()
	if _, err := store.Publish("r1", input); err != nil {
		t.Fatal(err)
	}
	input.Comments[0].ClaimUnchanged = true
	input.Comments[0].Label = "issue"
	input.Comments[0].Blocking = true
	second, err := store.Publish("r2", input)
	if err != nil || len(second.Comments) != 1 {
		t.Fatalf("changed review state not delivered: %#v %v", second, err)
	}
	if c := second.Comments[0]; c.Revision != 1 || !c.ClaimUnchanged || !c.Blocking {
		t.Fatalf("redelivered comment = %#v, want revision 1 with the new state", c)
	}
	if again, err := store.Publish("r3", input); err != nil || len(again.Comments) != 0 {
		t.Fatalf("unchanged comment repeated: %#v %v", again, err)
	}
	resolved := input
	resolved.Comments = nil
	if _, err := store.Publish("r4", resolved); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Publish("r5", input)
	if err != nil || len(reopened.Comments) != 1 || reopened.Comments[0].Revision != 1 {
		t.Fatalf("reopened comment not delivered: %#v %v", reopened, err)
	}
}

func TestPublishDeliversEverySummary(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	input := sampleBatch()
	input.Comments = []Comment{{ID: "review-summary", Body: "LGTM", Scope: "review"}}
	for _, request := range []string{"first", "second"} {
		batch, err := store.Publish(request, input)
		if err != nil || len(batch.Comments) != 1 {
			t.Fatalf("%s summary not delivered: %#v %v", request, batch, err)
		}
	}
}

func TestAckAcceptsARevisionClassifiedInAnEarlierBatch(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	input := sampleBatch()
	first, err := store.Publish("r1", input)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.transaction(func(state *journal) error {
		state.Preferences = map[string]preferenceCheckpoint{checkpointKey(first.ID, first.Comments[0]): {DecisionHash: digest("ignored"), Outcome: PreferenceOutcome{CommentID: first.Comments[0].ID, Revision: 1, Status: "ignored"}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	input.Comments[0].ClaimUnchanged = true
	second, err := store.Publish("r2", input)
	if err != nil || len(second.Comments) != 1 {
		t.Fatalf("redelivery: %#v %v", second, err)
	}
	if err := store.Ack(second.ID); err != nil {
		t.Fatalf("ack of a redelivered, already classified revision: %v", err)
	}
}

func TestPublishAcceptsAFileOutsideTheRepository(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"/home/u/notes/plan.md", "C:/Users/u/notes/plan.md"} {
		input := sampleBatch()
		input.Comments[0].ID = fmt.Sprintf("outside-%d", i)
		input.Comments[0].Path = name
		if _, err := store.Publish(fmt.Sprintf("outside-%d", i), input); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for i, name := range []string{"/home/u/../etc/passwd", "../secret", "a\\b", "/home/u//x"} {
		input := sampleBatch()
		input.Comments[0].Path = name
		if _, err := store.Publish(fmt.Sprintf("bad-%d", i), input); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestPublishRedeliversChangedSecondaryPinTarget(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	input := sampleBatch()
	pin := &PinContext{Route: "/", Selector: "#primary", AdditionalTargets: []PinTargetContext{
		{ID: "target-two", PinContext: PinContext{Route: "/", Selector: "#secondary"}},
	}}
	input.Comments[0].Pin = pin
	if _, err := store.Publish("original-target", input); err != nil {
		t.Fatal(err)
	}
	pin.AdditionalTargets[0].Viewport.Width = 400
	unchanged, err := store.Publish("resized-target", input)
	if err != nil || len(unchanged.Comments) != 0 {
		t.Fatalf("viewport-only change redelivered: %+v, %v", unchanged.Comments, err)
	}
	pin.AdditionalTargets[0].Selector = "#moved"
	moved, err := store.Publish("moved-target", input)
	if err != nil || len(moved.Comments) != 1 || moved.Comments[0].Revision != 1 ||
		moved.Comments[0].Pin.AdditionalTargets[0].Selector != "#moved" {
		t.Fatalf("expected one updated thread at revision 1: %+v, %v", moved.Comments, err)
	}
}

func TestPublishRedeliversChangedThreadReferencesWithoutNewRevision(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	input := sampleBatch()
	input.Comments[0].Pin = &PinContext{Route: "/", Selector: "#primary"}
	if _, err := store.Publish("original-references", input); err != nil {
		t.Fatal(err)
	}
	input.Comments[0].RelatedThreadIDs = []string{"c_related"}
	changed, err := store.Publish("changed-references", input)
	if err != nil || len(changed.Comments) != 1 || changed.Comments[0].Revision != 1 ||
		!slices.Equal(changed.Comments[0].RelatedThreadIDs, []string{"c_related"}) {
		t.Fatalf("expected one updated thread at revision 1: %+v, %v", changed.Comments, err)
	}
	unchanged, err := store.Publish("unchanged-references", input)
	if err != nil || len(unchanged.Comments) != 0 {
		t.Fatalf("unchanged references redelivered: %+v, %v", unchanged.Comments, err)
	}
}
