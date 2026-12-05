package preferences

import (
	"bytes"
	"encoding/json"
	"os"
)

// YardRetire stops applying a rule; its evidence is kept.
func (s *Store) YardRetire(id string) error {
	_, err := s.retire(id)
	return err
}

// YardCreateRule records an explicit rule the user created in the Yard, for
// example from a review comment that was ignored as too vague.
// cwd names the repository a repository-scoped rule belongs to when repoKey
// is empty.
func (s *Store) YardCreateRule(directive, scope, repoKey, cwd string, surfaces []string, feedback string) (CaptureResult, error) {
	return s.Capture(CaptureInput{Feedback: feedback, Directive: directive, Scope: scope, RepoKey: repoKey, CWD: cwd, Surfaces: surfaces, Explicit: true, Source: "cli", SessionID: "yard", TurnID: randomID()})
}

// pendingEntries reads the pending observation queue without locking; the
// Yard only displays it.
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
