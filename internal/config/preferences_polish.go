package config

import (
	"strconv"
	"time"
)

// A nil Auto is kept apart from an explicit false so the setting round-trips
// as written.
type AutoPolish struct {
	Auto     *bool  `json:"auto,omitempty"`
	Interval string `json:"interval,omitempty"`
}

const DefaultAutoPolishInterval = 24 * time.Hour

const maxAutoPolishInterval = 365 * 24 * time.Hour

func (p AutoPolish) Enabled() bool { return p.Auto != nil && *p.Auto }

func (p AutoPolish) Every() time.Duration {
	if every, ok := ParseAutoPolishInterval(p.Interval); ok {
		return every
	}
	return DefaultAutoPolishInterval
}

func ParseAutoPolishInterval(text string) (time.Duration, bool) {
	units := map[byte]time.Duration{'h': time.Hour, 'd': 24 * time.Hour}
	if len(text) < 2 || text[0] < '0' || text[0] > '9' {
		return 0, false
	}
	unit, ok := units[text[len(text)-1]]
	count, err := strconv.Atoi(text[:len(text)-1])
	if !ok || err != nil || count < 1 || count > int(maxAutoPolishInterval/time.Hour) {
		return 0, false
	}
	every := time.Duration(count) * unit
	return every, every <= maxAutoPolishInterval
}

func checkedAutoPolish(p AutoPolish, path string) AutoPolish {
	if _, ok := ParseAutoPolishInterval(p.Interval); p.Interval != "" && !ok {
		warnf("invalid preferences_maintenance.polish.interval %q in %s (want whole hours or days such as \"12h\" or \"1d\", at least 1h); using 1d", p.Interval, path)
		p.Interval = ""
	}
	return p
}
