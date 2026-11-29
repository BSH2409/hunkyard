package preferences

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func jsonLine(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded) + "\n"
}

// claudeStream is a claude stream-json run that sends chunks as text
// deltas and, when result is not nil, ends with a result line.
func claudeStream(t *testing.T, result map[string]any, chunks ...string) string {
	t.Helper()
	var stream strings.Builder
	for _, chunk := range chunks {
		stream.WriteString(jsonLine(t, map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "text_delta", "text": chunk}}}))
	}
	if result != nil {
		stream.WriteString(jsonLine(t, result))
	}
	return stream.String()
}

func notes(texts ...string) []AdviceEvent {
	events := []AdviceEvent{}
	for _, text := range texts {
		events = append(events, AdviceEvent{Kind: "note", Text: text})
	}
	return events
}

func TestReadAdviceStream(t *testing.T) {
	const decision = `{"action":"separate","reason":"Each repository chose this habit on its own."}`
	claudeNotes := []string{
		"Both rules keep test files out of commits and pushes.\n",
		"One is scoped to milo, the other to orion; the wording is identical.\nThe habit holds in both repositories, but each team chose it separately.\n\n",
	}
	cases := []struct {
		name, host, stream string
		events             []AdviceEvent
		text, failure      string
	}{
		{
			name: "claude fixture: thinking totals, notes in order, the marker split across chunks",
			host: "claude", stream: readFixture(t, "advice-claude.jsonl"),
			events: append([]AdviceEvent{{Kind: "thinking", Tokens: 50}, {Kind: "thinking", Tokens: 239}}, notes(claudeNotes...)...),
			text:   strings.Join(claudeNotes, "") + "DECISION: " + decision,
		},
		{
			name: "claude thinking totals are the stream's own and reported only when they grow", host: "claude",
			stream: `{"type":"system","subtype":"thinking_tokens","estimated_tokens":50,"estimated_tokens_delta":50}` + "\n" +
				`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"","estimated_tokens":999}}}` + "\n" +
				`{"type":"system","subtype":"thinking_tokens","estimated_tokens":50,"estimated_tokens_delta":0}` + "\n" +
				`{"type":"system","subtype":"thinking_tokens","estimated_tokens":30}` + "\n" +
				`{"type":"system","subtype":"thinking_tokens","estimated_tokens":null}` + "\n" +
				`{"type":"system","subtype":"informational","estimated_tokens":400}` + "\n" +
				`{"type":"system","subtype":"thinking_tokens","estimated_tokens":120,"estimated_tokens_delta":70}` + "\n",
			events: []AdviceEvent{{Kind: "thinking", Tokens: 50}, {Kind: "thinking", Tokens: 120}},
		},
		{
			name: "claude marker inside one chunk", host: "claude",
			stream: claudeStream(t, nil, "The rules match.\n", "I keep them apart.\nDECISION: "+decision),
			events: notes("The rules match.\n", "I keep them apart.\n"),
			text:   "The rules match.\nI keep them apart.\nDECISION: " + decision,
		},
		{
			name: "claude marker split after its first letter", host: "claude",
			stream: claudeStream(t, nil, "Same habit.\nD", "ECISION: "+decision),
			events: notes("Same habit.\n"),
			text:   "Same habit.\nDECISION: " + decision,
		},
		{
			name: "claude marker split across three chunks", host: "claude",
			stream: claudeStream(t, nil, "Same habit.\nDEC", "ISI", "ON: "+decision),
			events: notes("Same habit.\n"),
			text:   "Same habit.\nDECISION: " + decision,
		},
		{
			name: "claude text that only looks like the marker's start is released", host: "claude",
			stream: claudeStream(t, nil, "DEC", "IDED to keep them.\nDE"),
			events: notes("DECIDED to keep them.\n", "DE"),
			text:   "DECIDED to keep them.\nDE",
		},
		{
			name: "claude result is authoritative", host: "claude",
			stream: claudeStream(t, map[string]any{"type": "result", "is_error": false, "result": "final DECISION: " + decision}, "partial"),
			events: notes("partial"),
			text:   "final DECISION: " + decision,
		},
		{
			name: "claude result with is_error is a failure", host: "claude",
			stream:  claudeStream(t, map[string]any{"type": "result", "subtype": "success", "is_error": true, "result": "Not logged in · Please run /login"}),
			events:  notes(),
			failure: "Not logged in · Please run /login",
		},
		{
			name: "claude malformed and unknown lines are skipped", host: "claude",
			stream: "not json\n{\"type\":\"rate_limit_event\"}\n{\"type\":\"stream_event\",\"event\":{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\"}}}\n[1,2]\n" + claudeStream(t, nil, "kept"),
			events: notes("kept"),
			text:   "kept",
		},
		{
			name: "codex fixture: warnings ignored, reasoning and message are notes", host: "codex",
			stream: readFixture(t, "advice-codex.jsonl"),
			events: notes("Comparing the two directives and their scopes.\n", "Both rules keep test files out of commits and pushes.\nOne is scoped to milo, the other to orion; the wording is identical.\n\n"),
			text:   "Both rules keep test files out of commits and pushes.\nOne is scoped to milo, the other to orion; the wording is identical.\n\nDECISION: " + decision,
		},
		{
			name: "codex turn.failed is a failure", host: "codex",
			stream:  `{"type":"turn.started"}` + "\n" + `{"type":"turn.failed","error":{"message":"stream disconnected before completion"}}` + "\n",
			events:  notes(),
			failure: "stream disconnected before completion",
		},
		{
			name: "codex error event is a failure", host: "codex",
			stream:  `{"type":"error","message":"unexpected status 401 Unauthorized"}` + "\n",
			events:  notes(),
			failure: "unexpected status 401 Unauthorized",
		},
		{
			name: "codex malformed and unknown lines are skipped", host: "codex",
			stream: "{\n{\"type\":\"item.started\",\"item\":{\"type\":\"agent_message\",\"text\":\"draft\"}}\n" + `{"type":"item.completed","item":{"type":"agent_message","text":"done"}}`,
			events: notes("done\n"),
			text:   "done",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := []AdviceEvent{}
			text, err := readAdviceStream(tc.host, decisionMarker, strings.NewReader(tc.stream), func(event AdviceEvent) { events = append(events, event) })
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("err = %v, want %q", err, tc.failure)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(events, tc.events) {
				t.Errorf("events = %+v\nwant     %+v", events, tc.events)
			}
			if text != tc.text {
				t.Errorf("text = %q, want %q", text, tc.text)
			}
			for _, event := range events {
				if strings.Contains(event.Text, "DECISION") || strings.Contains(event.Text, `"action"`) {
					t.Errorf("note %q leaks the decision", event.Text)
				}
			}
		})
	}
}

func TestReadAdviceStreamWithoutProgress(t *testing.T) {
	text, err := readAdviceStream("claude", decisionMarker, strings.NewReader(readFixture(t, "advice-claude.jsonl")), nil)
	if err != nil || !strings.Contains(text, "DECISION:") {
		t.Fatalf("text %q err %v", text, err)
	}
}
