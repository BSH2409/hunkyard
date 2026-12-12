package preferences

import (
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

func modelRequestTelemetryEnabled() bool {
	global, _, err := config.LoadConfigFile(config.GlobalConfigPath())
	return err == nil && global.TelemetryModelRequests
}

func (s *Store) recordModelRequest(payload map[string]any) {
	session, status := hookContextID(payload), textField(payload["status"])
	if session == "" || status != "completed" && status != "failed" && status != "cancelled" {
		return
	}
	s.traceIdentity(session, "")
	fields := map[string]any{"outcome": status}
	counters := record(payload["token_usage"])
	tokens := map[string]int{}
	for _, key := range []string{"input_tokens", "cached_input_tokens", "cache_write_input_tokens", "output_tokens", "reasoning_output_tokens", "total_tokens"} {
		if count, ok := integer(counters[key]); ok && count >= 0 {
			tokens[key] = count
		}
	}
	if len(tokens) > 0 {
		fields["token_usage"] = tokens
	}
	telemetry.Record("model_request", fields)
}
