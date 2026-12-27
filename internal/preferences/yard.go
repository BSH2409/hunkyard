package preferences

import (
	"bytes"
	"encoding/json"
	"os"
)

func (s *Store) YardRetire(id string) error {
	_, err := s.retire(id)
	return err
}

func (s *Store) YardCreateRule(directive, scope, repoKey, cwd string, surfaces []string, feedback string) (CaptureResult, error) {
	return s.Capture(CaptureInput{Feedback: feedback, Directive: directive, Scope: scope, RepoKey: repoKey, CWD: cwd, Surfaces: surfaces, Explicit: true, Source: "cli", SessionID: "yard", TurnID: randomID()})
}

func (s *Store) pendingEntries() ([]observation, error) {
	data, err := regularFile(s.dataPath("observations", "pending.jsonl"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []observation
	for _, line := range bytes.Split(data, []byte("\n")) {
		var o observation
		if json.Unmarshal(line, &o) == nil && o.ID != "" {
			entries = append(entries, o)
		}
	}
	return entries, nil
}
