package preferences

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
)

// unprocessedObservations reads the pending observations no rule of current
// has used, without locking. It skips a line it cannot read; maintenance,
// which works the queue off, quarantines one instead.
func (s *Store) unprocessedObservations(current *generation) ([]observation, error) {
	data, err := regularFile(s.dataPath("observations", "pending.jsonl"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var processed []string
	if current != nil {
		processed = current.ProcessedIDs
	}
	var waiting []observation
	for _, line := range bytes.Split(data, []byte("\n")) {
		var o observation
		if json.Unmarshal(line, &o) == nil && o.ID != "" && !slices.Contains(processed, o.ID) {
			waiting = append(waiting, o)
		}
	}
	return waiting, nil
}

// unprocessedCount is how many observations wait, or 0 when the queue cannot
// be read.
func (s *Store) unprocessedCount(current *generation) int {
	waiting, _ := s.unprocessedObservations(current)
	return len(waiting)
}
