package daemon

import (
	"strings"
	"testing"
)

func TestOpenReviewNoteIsForAgents(t *testing.T) {
	for _, name := range []string{"CODEX_THREAD_ID", "CODEX_SESSION_ID", "CLAUDE_CODE_SESSION_ID", "CLAUDE_SESSION_ID"} {
		t.Setenv(name, "")
	}
	for _, tc := range []struct {
		name, owner, info string
		quiet             bool
		says, omits       string
	}{
		{"live review", "claude:one", `{"review_type":"live"}`, false, "hunkyard checklist --session 012345abcdef", ""},
		{"code review", "codex:one", `{"mode":"git"}`, false, "hunkyard ask --session 012345abcdef", "checklist"},
		{"quiet", "claude:one", `{"review_type":"live"}`, true, "", "hunkyard"},
		{"a person's terminal", "", `{"review_type":"live"}`, false, "", "hunkyard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HUNKYARD_OWNER_ID", tc.owner)
			note := openReviewNote([]byte(tc.info), "012345abcdef", tc.quiet)
			if !strings.Contains(note, tc.says) || tc.omits != "" && strings.Contains(note, tc.omits) {
				t.Errorf("note = %q, want it to say %q and omit %q", note, tc.says, tc.omits)
			}
		})
	}
}
