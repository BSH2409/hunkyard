package preferences

import (
	"encoding/json"
	"os"
	"testing"
)

func TestUnprocessedObservations(t *testing.T) {
	s := testStore(t)
	if waiting, err := s.unprocessedObservations(nil); err != nil || waiting != nil {
		t.Fatalf("without a queue: %v, %v", waiting, err)
	}
	if _, err := s.Capture(captureInput()); err != nil {
		t.Fatal(err)
	}
	// A rule made by hand leaves its observation in the queue, processed.
	if _, err := s.CreateRuleByHand("Prefer early returns.", "global", "", []string{"ruby"}); err != nil {
		t.Fatal(err)
	}
	queue, err := os.OpenFile(s.dataPath("observations", "pending.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := queue.WriteString("not-json\n{}\n"); err != nil {
		t.Fatal(err)
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	current, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}

	waiting, err := s.unprocessedObservations(current)
	if err != nil || len(waiting) != 1 || s.unprocessedCount(current) != 1 {
		t.Fatalf("waiting = %+v, %v; want the captured observation only", waiting, err)
	}
	if all, _ := s.unprocessedObservations(nil); len(all) != 2 {
		t.Errorf("without a generation %d wait, want 2", len(all))
	}
	inventory, err := s.Inventory("")
	if err != nil || len(inventory.Observations) != 1 || inventory.Observations[0].ID != waiting[0].ID {
		listed, _ := json.Marshal(inventory.Observations)
		t.Errorf("the inventory lists %s, %v", listed, err)
	}
}
