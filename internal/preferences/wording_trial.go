package preferences

import (
	"encoding/json"
	"maps"
	"os"
	"time"
)

const (
	wordingArmOriginal = "original"
	wordingArmReworded = "reworded"
)

// wordingTrial replaces the directives of some pack rules for half of the
// sessions, chosen by a hash of the session, so grading can compare how
// often edits follow each wording. The store keeps the original text; the
// grader judges against it in both arms.
type wordingTrial struct {
	Name string `json:"name"`
	// Directives maps "pack/key" to the reworded directive.
	Directives map[string]string `json:"directives"`
}

func (s *Store) loadWordingTrial() *wordingTrial {
	data, err := regularFile(s.dataPath("wording-trial.json"))
	if err != nil {
		return nil
	}
	var trial wordingTrial
	if json.Unmarshal(data, &trial) != nil || trial.Name == "" || len(trial.Directives) == 0 {
		return nil
	}
	return &trial
}

// joinWordingTrial notes the session the running hook serves. Subagents
// share their parent's session and so its arm.
func (s *Store) joinWordingTrial(session string) {
	if session != "" {
		s.wordingSession, s.wording = session, s.loadWordingTrial()
	}
}

// wordingArm is the arm of the session the running hook serves, or "" when
// no trial runs or no session is known.
func (s *Store) wordingArm() string {
	if s.wording == nil {
		return ""
	}
	if digest(s.wording.Name + "\x00" + s.wordingSession)[0]%2 == 0 {
		return wordingArmOriginal
	}
	return wordingArmReworded
}

// wordingSessionRef is a hash of the session in the trial, or "".
func (s *Store) wordingSessionRef() string {
	if s.wording == nil {
		return ""
	}
	return digest(s.wordingSession)[:16]
}

// reworded returns rules with the trial's directives in place of the
// originals for a session in the reworded arm. Changed rules are copies, so
// the loaded generation keeps its text.
func (s *Store) reworded(rules []rule) []rule {
	if s.wordingArm() != wordingArmReworded {
		return rules
	}
	directives := s.wording.Directives
	out := make([]rule, len(rules))
	for i, r := range rules {
		out[i] = r
		if text := directives[textField(r["pack"])+"/"+textField(r["pack_key"])]; text != "" && r["origin"] == "team_pack" {
			copied := maps.Clone(r)
			copied["directive"] = text
			out[i] = copied
		}
	}
	return out
}

// recordWordingOutcomes keeps each graded outcome with its sample's arm.
func (s *Store) recordWordingOutcomes(sample gradingSample, outcomes map[string]string) error {
	trial := s.loadWordingTrial()
	if sample.Arm == "" || trial == nil {
		return nil
	}
	file, err := os.OpenFile(s.dataPath("wording-trial-grades.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	at := s.config.Clock().UTC().Format(time.RFC3339)
	encoder := json.NewEncoder(file)
	for id, outcome := range outcomes {
		if err := encoder.Encode(map[string]string{"at": at, "trial": trial.Name, "arm": sample.Arm, "session": sample.Session, "rule": id, "language": sample.Language, "outcome": outcome}); err != nil {
			return err
		}
	}
	return nil
}
