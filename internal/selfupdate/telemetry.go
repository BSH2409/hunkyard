package selfupdate

import (
	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// recordUpdate reports a check or an install with versions only. to is the
// release looked up or installed, "" when the lookup failed.
func recordUpdate(action, outcome, to string) {
	if !telemetry.Enabled() {
		return
	}
	fields := map[string]any{"action": action, "outcome": outcome, "from": buildinfo.Version}
	if to != "" {
		fields["to"] = to
	}
	telemetry.Record("update", fields)
}

func checkOutcome(latest string) string {
	if IsNewerVersion(latest, buildinfo.Version) {
		return "newer"
	}
	return "current"
}
