package preferences

import (
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

const packUpdatesInterval = 24 * time.Hour

// PackUpdate is a pack whose source now holds other rules than the installed ones.
type PackUpdate struct {
	Pack    string `json:"pack"`
	Added   int    `json:"added"`
	Changed int    `json:"changed"`
	Removed int    `json:"removed"`
	// InstalledDigest ties the finding to the content it was compared with.
	InstalledDigest string `json:"installed_digest"`
}

type packUpdatesCheck struct {
	CheckedAt time.Time    `json:"checked_at"`
	Packs     []PackUpdate `json:"packs"`
}

// CheckPackUpdates reads the pack sources at most once a day and answers from the
// last look in between. A source it cannot read is left out until the next look.
func (s *Store) CheckPackUpdates() ([]PackUpdate, error) {
	installed := s.loadPackRegistry().Packs
	maps.DeleteFunc(installed, func(_ string, entry packEntry) bool { return entry.Source == nil || entry.Disabled })
	if len(installed) == 0 {
		return nil, nil
	}
	path := s.dataPath("pack-updates.json")
	var check packUpdatesCheck
	if data, err := regularFile(path); err == nil && json.Unmarshal(data, &check) != nil {
		check = packUpdatesCheck{}
	}
	now := s.config.Clock()
	if age := now.Sub(check.CheckedAt); age < 0 || age >= packUpdatesInterval {
		check.CheckedAt = now
		// Recorded first, so other sessions do not look at the same time.
		if err := check.save(path); err != nil {
			return nil, err
		}
		check.Packs = s.comparePackSources(installed)
		if err := check.save(path); err != nil {
			return nil, err
		}
	}
	return slices.DeleteFunc(check.Packs, func(update PackUpdate) bool {
		entry, isInstalled := installed[update.Pack]
		return !isInstalled || entry.Digest != update.InstalledDigest
	}), nil
}

func (check packUpdatesCheck) save(path string) error {
	data, err := json.Marshal(check)
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(path, append(data, '\n'), 0o600)
}

func (s *Store) comparePackSources(installed map[string]packEntry) []PackUpdate {
	var checkouts packCheckouts
	defer checkouts.remove()
	var found []PackUpdate
	for _, name := range slices.Sorted(maps.Keys(installed)) {
		folder, _, err := checkouts.fetch(*installed[name].Source)
		if err != nil {
			continue
		}
		preview, err := s.importPack(folder, packTarget{scope: "global"}, true)
		if err != nil || preview.Added+preview.Changed+preview.Removed == 0 {
			continue
		}
		found = append(found, PackUpdate{Pack: name, Added: preview.Added, Changed: preview.Changed, Removed: preview.Removed, InstalledDigest: installed[name].Digest})
	}
	return found
}
