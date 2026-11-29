package feedback

import (
	"encoding/json"
	"testing"
)

func TestAwaitCommandCarriesTheOwner(t *testing.T) {
	for _, tc := range []struct {
		owner, want string
	}{
		{"", "hunkyard feedback await --session 012345abcdef --json"},
		{"claude:3f2a-b9", "HUNKYARD_OWNER_ID=claude:3f2a-b9 hunkyard feedback await --session 012345abcdef --json"},
		{"my plugin:it's", `HUNKYARD_OWNER_ID='my plugin:it'"'"'s' hunkyard feedback await --session 012345abcdef --json`},
	} {
		t.Run(tc.owner, func(t *testing.T) {
			t.Setenv("HUNKYARD_OWNER_ID", tc.owner)
			if got := AwaitCommand("012345abcdef"); got != tc.want {
				t.Fatalf("AwaitCommand = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPendingResultAddsGuidanceOnlyToPending(t *testing.T) {
	t.Setenv("HUNKYARD_OWNER_ID", "")
	for _, tc := range []struct {
		name, content string
		guided        bool
	}{
		{"pending", `{"status":"pending","session_id":"012345abcdef","batches":[]}`, true},
		{"published", `{"status":"published","batches":[{"id":"b"}]}`, false},
		{"paused", `{"status":"paused"}`, false},
		{"not JSON", `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := PendingResult([]byte(tc.content), "012345abcdef")
			if !tc.guided {
				if string(got) != tc.content {
					t.Fatalf("PendingResult changed %q to %q", tc.content, got)
				}
				return
			}
			var result map[string]any
			if err := json.Unmarshal(got, &result); err != nil {
				t.Fatal(err)
			}
			if result["status"] != "pending" || result["session_id"] != "012345abcdef" || result["batches"] == nil {
				t.Fatalf("PendingResult dropped a field: %s", got)
			}
			if result["next_command"] != "hunkyard feedback await --session 012345abcdef --json" || result["instruction"] != PendingInstruction {
				t.Fatalf("PendingResult guidance = %s", got)
			}
		})
	}
}
