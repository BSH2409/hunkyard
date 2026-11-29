package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// AutoPolish schedules Polish after automatic maintenance, under
// preferences_maintenance.polish. It is off unless Auto is true; a nil
// pointer is kept apart from an explicit false so the setting round-trips
// as written. Interval unset or invalid means a day. Polish
// runs the adviser preferences_adviser chooses for it; this setting only
// says whether and how often.
type AutoPolish struct {
	Auto     *bool  `json:"auto,omitempty"`
	Interval string `json:"interval,omitempty"`
}

// DefaultAutoPolishInterval is how often auto polish runs when the
// interval is unset or invalid.
const DefaultAutoPolishInterval = 24 * time.Hour

const maxAutoPolishInterval = 365 * 24 * time.Hour

// Enabled is whether auto polish runs: only when auto is true.
func (p AutoPolish) Enabled() bool { return p.Auto != nil && *p.Auto }

// Every is the interval between two auto polish runs.
func (p AutoPolish) Every() time.Duration {
	if every, ok := ParseAutoPolishInterval(p.Interval); ok {
		return every
	}
	return DefaultAutoPolishInterval
}

// ParseAutoPolishInterval reads a whole number of hours or days, such as
// "12h", "1d" or "7d": at least an hour and at most a year.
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

// checkedAutoPolish is p without an interval it cannot use, warning on
// stderr, so the default applies.
func checkedAutoPolish(p AutoPolish, path string) AutoPolish {
	if _, ok := ParseAutoPolishInterval(p.Interval); p.Interval != "" && !ok {
		fmt.Fprintf(os.Stderr, "Warning: invalid preferences_maintenance.polish.interval %q in %s (want whole hours or days such as \"12h\" or \"1d\", at least 1h); using 1d\n", p.Interval, path)
		p.Interval = ""
	}
	return p
}
