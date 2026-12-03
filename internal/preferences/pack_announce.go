package preferences

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	// packAnnouncementLimit is how many packs one announcement names.
	packAnnouncementLimit = 3
	// packFlashFor is how long the status line shows the last announcement.
	packFlashFor = 10 * time.Second
)

// packAnnouncement is the line shown when pack rules load: for each pack
// that presents itself, its emoji and one of its status lines with the
// number of its rules that loaded. It is empty when no such pack loaded.
func packAnnouncement(loaded []rule, packs map[string]packEntry, seed string) string {
	counts := map[string]int{}
	for _, r := range loaded {
		if name := textField(r["pack"]); len(packs[name].Lines) > 0 {
			counts[name]++
		}
	}
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] != counts[names[j]] {
			return counts[names[i]] > counts[names[j]]
		}
		return names[i] < names[j]
	})
	parts := []string{}
	for _, name := range names[:min(len(names), packAnnouncementLimit)] {
		entry := packs[name]
		line := fillCount(pickMessage(entry.Lines, seed+name), counts[name])
		if entry.Title != "" && !strings.Contains(strings.ToLower(line), strings.ToLower(entry.Title)) {
			line = entry.Title + ": " + line
		}
		parts = append(parts, strings.TrimSpace(entry.Emoji+" "+line))
	}
	return strings.Join(parts, " · ")
}

type packFlash struct {
	At   string `json:"at"`
	Text string `json:"text"`
}

// announcePacks returns the announcement for the loaded rules and leaves it
// for the status line to show briefly.
func (s *Store) announcePacks(loaded []rule, seed string) string {
	text := packAnnouncement(loaded, s.loadPackRegistry().Packs, seed)
	if text == "" {
		return ""
	}
	if data, err := json.Marshal(packFlash{At: s.config.Clock().UTC().Format(time.RFC3339), Text: text}); err == nil {
		_ = atomicReplace(s.dataPath("pack-flash.json"), data)
	}
	return text
}

// recentPackAnnouncement is the last announcement while it is still fresh.
func (s *Store) recentPackAnnouncement() string {
	data, err := os.ReadFile(s.dataPath("pack-flash.json"))
	if err != nil {
		return ""
	}
	var flash packFlash
	if json.Unmarshal(data, &flash) != nil {
		return ""
	}
	at, err := time.Parse(time.RFC3339, flash.At)
	if age := s.config.Clock().Sub(at); err != nil || age < 0 || age > packFlashFor {
		return ""
	}
	return flash.Text
}
