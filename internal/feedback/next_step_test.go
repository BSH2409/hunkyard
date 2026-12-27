package feedback

import (
	"encoding/json"
	"strings"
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

func TestOpenReviewNoteOffersWhatTheReviewCanShow(t *testing.T) {
	t.Setenv("HUNKYARD_OWNER_ID", "claude:one")
	for name, live := range map[string]bool{"code": false, "live": true} {
		t.Run(name, func(t *testing.T) {
			note := OpenReviewNote("012345abcdef", live)
			if !strings.Contains(note, "HUNKYARD_OWNER_ID=claude:one hunkyard ask --session 012345abcdef") {
				t.Errorf("note lacks the ask command: %s", note)
			}
			if got := strings.Contains(note, "hunkyard checklist"); got != live {
				t.Errorf("mentions the checklist = %v, want %v: %s", got, live, note)
			}
		})
	}
}

func TestWithNextStep(t *testing.T) {
	const review = "012345abcdef"
	t.Setenv("HUNKYARD_OWNER_ID", "claude:one")
	owned := "HUNKYARD_OWNER_ID=claude:one hunkyard "
	learn := owned + "feedback learn --session " + review + " --batch b1 --decisions FILE --json"
	ack := owned + "feedback ack --session " + review + " --batch b1 --json"
	for _, tc := range []struct {
		name, content, command string
		says, omits            []string
	}{
		{"pending", `{"status":"pending","batches":[]}`, owned + "feedback await --session " + review + " --json", []string{"background task"}, nil},
		{"human comment", `{"status":"published","batches":[{"id":"b1","comments":[{"id":"c1","revision":1,"body":"x"}]}]}`, learn, []string{`"kind":"ignore"`, "naming"}, []string{"pin.", "claim_unchanged", "selected_skills", "decisions holds"}},
		{"several batches", `{"status":"published","batches":[{"id":"b1","comments":[{"id":"c1"}]},{"id":"b2"}]}`, learn, []string{"2 batches are waiting"}, nil},
		{"pin", `{"status":"published","batches":[{"id":"b1","comments":[{"id":"c1","outdated":true,"pin":{}}]}]}`, learn, []string{"pin.selector"}, []string{"current diff"}},
		{"reviewer's own edit", `{"status":"published","batches":[{"id":"b1","comments":[{"id":"c1","scope":"edit"}]}]}`, learn, []string{"made on disk"}, nil},
		{"answered but unchanged", `{"status":"published","batches":[{"id":"b1","comments":[{"id":"c1","claim_unchanged":true}]}]}`, learn, []string{"claim_unchanged"}, nil},
		{"nothing to classify", `{"status":"published","batches":[{"id":"b1","comments":[]}]}`, ack, []string{"no reviewer comments"}, []string{"kind"}},
		{"empty approval", `{"status":"published","batches":[{"id":"b1","disposition":"approve","comments":[]}]}`, "", []string{"approved"}, []string{"classify"}},
		{"approval with unchecked screens", `{"status":"published","batches":[{"id":"b1","disposition":"approve","comments":[],"review_checklist":[{"id":"pay","title":"Pay","route":"/pay","reviewed":false}]}]}`, ack, []string{"never count it as approved"}, nil},
		{"approval with every screen checked", `{"status":"published","batches":[{"id":"b1","disposition":"approve","comments":[],"review_checklist":[{"id":"pay","title":"Pay","route":"/pay","reviewed":true}]}]}`, "", []string{"approved"}, []string{"classify"}},
		{"checklist", `{"status":"published","batches":[{"id":"b1","comments":[],"review_checklist":[{"id":"pay","title":"Pay","route":"/pay","reviewed":false}]}]}`, ack, []string{"never count it as approved", owned + "checklist --session " + review}, nil},
		{"changed skill", `{"status":"published","batches":[{"id":"b1"}],"blocked_skills":{"b1":"tidy changed"}}`, "", []string{"tidy changed", "--skills-file"}, nil},
		{"classified", `{"status":"classified","report":{"batch_id":"b1"}}`, ack, []string{"--reply-to COMMENT_ID --author Claude"}, nil},
		{"more waiting", `{"status":"acknowledged","disposition":"request_changes","pending":2}`, owned + "feedback await --session " + review + " --json", []string{"2 more"}, nil},
		{"approved", `{"status":"acknowledged","disposition":"approve","pending":0}`, "", []string{"approved"}, nil},
		{"next round", `{"status":"acknowledged","disposition":"request_changes","pending":0}`, owned + "--session " + review, []string{"next round"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var result map[string]any
			if err := json.Unmarshal(WithNextStep([]byte(tc.content), review), &result); err != nil {
				t.Fatal(err)
			}
			if command, _ := result["next_command"].(string); command != tc.command {
				t.Errorf("next_command = %q, want %q", command, tc.command)
			}
			instruction, _ := result["instruction"].(string)
			for _, part := range tc.says {
				if !strings.Contains(instruction, part) {
					t.Errorf("instruction lacks %q: %s", part, instruction)
				}
			}
			for _, part := range tc.omits {
				if strings.Contains(instruction, part) {
					t.Errorf("instruction mentions %q without need: %s", part, instruction)
				}
			}
		})
	}
	for name, content := range map[string]string{
		"paused":              `{"status":"paused"}`,
		"older daemon's ack":  `{"status":"acknowledged"}`,
		"nothing is JSON":     `{`,
		"published but empty": `{"status":"published","batches":[]}`,
	} {
		if got := WithNextStep([]byte(content), review); string(got) != content {
			t.Errorf("%s: changed to %s", name, got)
		}
	}
}
