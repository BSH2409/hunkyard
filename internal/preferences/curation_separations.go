package preferences

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/strictjson"
)

// separationFile records rule pairs the user said are not duplicates.
type separationFile struct {
	SchemaVersion int         `json:"schema_version"`
	Pairs         [][2]string `json:"pairs"`
}

func (s *Store) separatedPairs() [][2]string {
	var file separationFile
	data, err := regularFile(s.dataPath("yard-separations.json"))
	if err != nil || strictjson.Decode(data, &file) != nil || file.SchemaVersion != schemaVersion {
		return [][2]string{}
	}
	pairs := [][2]string{}
	for _, pair := range file.Pairs {
		if ids := sortedUnique(pair[:]); len(ids) == 2 && ids[0] != "" {
			pairs = append(pairs, [2]string{ids[0], ids[1]})
		}
	}
	return sortedPairs(pairs)
}

// joinsSeparatedPair is whether ids holds both rules of a pair the user
// kept separate, which a merge of ids would join.
func joinsSeparatedPair(ids []string, pairs [][2]string) bool {
	return slices.ContainsFunc(pairs, func(pair [2]string) bool {
		return slices.Contains(ids, pair[0]) && slices.Contains(ids, pair[1])
	})
}

func sortedPairs(pairs [][2]string) [][2]string {
	slices.SortFunc(pairs, func(a, b [2]string) int {
		return cmp.Or(strings.Compare(a[0], b[0]), strings.Compare(a[1], b[1]))
	})
	return slices.Compact(pairs)
}

func (s *Store) SeparateRules(ids []string) (CurationResult, error) {
	ids = sortedUnique(ids)
	if len(ids) < 2 {
		return CurationResult{}, &CurationError{Code: "needs_two_rules", Message: "Keeping rules separate needs at least two different rules."}
	}
	current, err := s.loadCurrent()
	if err != nil {
		return CurationResult{}, err
	}
	c, err := s.catalogFromGeneration(current)
	if err != nil {
		return CurationResult{}, err
	}
	for _, id := range ids {
		if _, err := c.knownRule(id); err != nil {
			return CurationResult{}, err
		}
	}
	name := s.dataPath("yard-separations.json")
	err = withFileLock(name+".lock", false, func() error {
		pairs := s.separatedPairs()
		added := false
		for i, first := range ids {
			for _, second := range ids[i+1:] {
				if pair := [2]string{first, second}; !slices.Contains(pairs, pair) {
					pairs = append(pairs, pair)
					added = true
				}
			}
		}
		if !added {
			return &CurationError{Code: "nothing_to_change", Message: "These rules are already kept separate."}
		}
		encoded, err := json.MarshalIndent(separationFile{SchemaVersion: schemaVersion, Pairs: sortedPairs(pairs)}, "", "  ")
		if err != nil {
			return err
		}
		return atomicReplace(name, append(encoded, '\n'))
	})
	if err != nil {
		return CurationResult{}, err
	}
	if err := s.recordActivity(ActivityEvent{Kind: activityCurated, Detail: "separated"}); err != nil {
		fmt.Fprintf(os.Stderr, "preferences: activity not recorded: %v\n", err)
	}
	return CurationResult{Status: "success", Action: "separated"}, nil
}
