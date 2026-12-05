package preferences

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"sort"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

const maxTelemetryPacks = 20

// hookTrace carries what one hook call reports in its telemetry event. A nil
// trace (outside the hook dispatcher) ignores every update.
type hookTrace struct{ outcome, errorClass string }

func (t *hookTrace) skip() {
	if t != nil && t.outcome == "ok" {
		t.outcome = "skipped"
	}
}

func (t *hookTrace) fail(class string) {
	if t != nil {
		t.outcome, t.errorClass = "error", class
	}
}

// errorClass maps an error to a fixed enum by type, never by its text, so no
// path or message from the machine reaches an event.
func errorClass(err error) string {
	var tooNew *StoreTooNewError
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	var execErr *exec.Error
	var pathErr *fs.PathError
	switch {
	case err == nil:
		return ""
	case lockBusy(err):
		return "store_locked"
	case errors.As(err, &tooNew), errors.Is(err, errStoreFormatOutdated):
		return "store_format_outdated"
	case errors.As(err, &syntax), errors.As(err, &typeErr):
		return "invalid_payload"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return "timeout"
	case errors.As(err, &execErr):
		return "spawn_failed"
	case errors.As(err, &pathErr), errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrPermission):
		return "io_error"
	}
	return "unknown"
}

// traceIdentity tells telemetry which host, session and repository this hook
// process works for; the repository key was already computed by the hook.
func (s *Store) traceIdentity(session, repoKey string) {
	if !telemetry.Enabled() {
		return
	}
	c := telemetry.Context{Host: s.hostKind, Repo: telemetry.RepoHash(repoKey)}
	if session != "" {
		c.Session = telemetry.HashSession(session)
	}
	telemetry.SetContext(c)
}

func (s *Store) recordHook(event string, start time.Time, trace *hookTrace) {
	if !telemetry.Enabled() {
		return
	}
	fields := map[string]any{"event": event, "duration_ms": telemetry.Since(start), "outcome": trace.outcome}
	if trace.errorClass != "" {
		fields["error_class"] = trace.errorClass
	}
	telemetry.Record("hook", fields)
}

func recordError(where string, err error) {
	telemetry.Record("error", map[string]any{"where": where, "error_class": errorClass(err)})
}

// recordDelivery reports the rules one hook or pack read handed to the agent.
func (s *Store) recordDelivery(trigger string, sel Selection, mode string) {
	if !telemetry.Enabled() {
		return
	}
	var sources map[string]string
	for _, r := range sel.rules {
		if r["origin"] == "team_pack" {
			sources = map[string]string{}
			for name, entry := range s.loadPackRegistry().Packs {
				if entry.Source != nil {
					sources[name] = entry.Source.Git
				}
			}
			break
		}
	}
	telemetry.Record("delivery", deliveryFields(trigger, sel, mode, sources))
}

// deliveryFields counts a selection by layer and pack. Pack names pass through
// PackLabel with sources (pack name to install source); rule text and IDs
// never leave.
func deliveryFields(trigger string, sel Selection, mode string, sources map[string]string) map[string]any {
	type packTotal struct{ Rules, Tokens int }
	byLayer := map[string]int{}
	packs := map[string]*packTotal{}
	sum := 0
	for _, r := range sel.rules {
		tokens := estimatedTokens(personaBullet(r))
		sum += tokens
		byLayer[selectionLayers[selectionGroup(r)]]++
		if r["origin"] == "team_pack" {
			label := telemetry.PackLabel(textField(r["pack"]), sources[textField(r["pack"])])
			if packs[label] == nil {
				packs[label] = &packTotal{}
			}
			packs[label].Rules++
			packs[label].Tokens += tokens
		}
	}
	labels := make([]string, 0, len(packs))
	for label := range packs {
		labels = append(labels, label)
	}
	sort.Slice(labels, func(i, j int) bool {
		if a, b := packs[labels[i]].Tokens, packs[labels[j]].Tokens; a != b {
			return a > b
		}
		return labels[i] < labels[j]
	})
	if len(labels) > maxTelemetryPacks {
		labels = labels[:maxTelemetryPacks]
	}
	byPack := map[string]any{}
	for _, label := range labels {
		byPack[label] = map[string]int{"rules": packs[label].Rules, "tokens": packs[label].Tokens}
	}
	tokens := sel.EstimatedTokens
	if tokens == 0 {
		tokens = sum
	}
	return map[string]any{"trigger": trigger, "rules": len(sel.rules), "tokens": tokens, "by_layer": byLayer, "by_pack": byPack, "omitted": sel.OmittedCount, "mode": mode}
}

// recordCapture reports what a capture did. Only the result's action enum and
// a fixed source leave; the feedback text never does.
func recordCapture(source string, result CaptureResult, err error) {
	if !telemetry.Enabled() {
		return
	}
	action := result.Action
	if err != nil {
		action = "error"
	}
	if source != "hook" && source != "cli" {
		source = "other"
	}
	telemetry.Record("capture", map[string]any{"action": action, "source": source})
}
