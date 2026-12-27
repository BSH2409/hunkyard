package session

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRepliesAtOrBeforeRound_HidesFutureReplies(t *testing.T) {
	parentRound := 1
	replies := []Reply{
		{ID: "rp1", ReviewRound: 1},
		{ID: "rp2", ReviewRound: 2},
		{ID: "rp3", ReviewRound: 3},
	}
	got := repliesAtOrBeforeRound(replies, 1, parentRound)
	if len(got) != 1 || got[0].ID != "rp1" {
		t.Fatalf("expected only rp1 at round<=1, got %+v", got)
	}
}

func TestRepliesAtOrBeforeRound_VisibleAtOwnRound(t *testing.T) {
	got := repliesAtOrBeforeRound([]Reply{{ID: "rp1", ReviewRound: 1}}, 1, 1)
	if len(got) != 1 {
		t.Fatalf("reply at own round must be visible, got %+v", got)
	}
}

func TestRepliesAtOrBeforeRound_LegacyFallsBackToParent(t *testing.T) {
	replies := []Reply{{ID: "rp_legacy"}}
	if got := repliesAtOrBeforeRound(replies, 1, 1); len(got) != 1 {
		t.Errorf("legacy reply on R1 parent must be visible at R1, got %+v", got)
	}
	if got := repliesAtOrBeforeRound(replies, 0, 1); len(got) != 0 {
		t.Errorf("legacy reply must be hidden when round<parent, got %+v", got)
	}
	if got := repliesAtOrBeforeRound(replies, 1, 2); len(got) != 0 {
		t.Errorf("legacy reply on R2 parent must be hidden at R1, got %+v", got)
	}
}

func TestRepliesAtOrBeforeRound_Chain(t *testing.T) {
	replies := []Reply{
		{ID: "rp1", ReviewRound: 1},
		{ID: "rp2", ReviewRound: 2},
		{ID: "rp3", ReviewRound: 3},
	}
	for _, tc := range []struct {
		round, want int
	}{
		{1, 1}, {2, 2}, {3, 3}, {4, 3},
	} {
		got := repliesAtOrBeforeRound(replies, tc.round, 1)
		if len(got) != tc.want {
			t.Errorf("round=%d: want %d replies, got %d (%+v)", tc.round, tc.want, len(got), got)
		}
	}
}

func TestCommentsAtOrBeforeRound_FiltersFutureReplies(t *testing.T) {
	cs := []Comment{
		{
			ID:          "c1",
			ReviewRound: 1,
			Replies: []Reply{
				{ID: "rp1", ReviewRound: 1},
				{ID: "rp2", ReviewRound: 2},
			},
		},
	}
	got := commentsAtOrBeforeRound(cs, 1)
	if len(got) != 1 {
		t.Fatalf("expected parent comment retained, got %+v", got)
	}
	if len(got[0].Replies) != 1 || got[0].Replies[0].ID != "rp1" {
		t.Errorf("expected only rp1 at round=1, got %+v", got[0].Replies)
	}
	if len(cs[0].Replies) != 2 {
		t.Errorf("input replies mutated: %+v", cs[0].Replies)
	}
}

func TestReply_RoundTripJSON(t *testing.T) {
	in := Reply{ID: "rp1", Body: "hi", CreatedAt: "now", ReviewRound: 2}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"review_round":2`; !strings.Contains(string(data), want) {
		t.Errorf("missing %s in %s", want, data)
	}
	var out Reply
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if out.ReviewRound != 2 {
		t.Errorf("round did not round-trip: got %d", out.ReviewRound)
	}

	zero, _ := json.Marshal(Reply{ID: "rp0", Body: "x", CreatedAt: "now"})
	if strings.Contains(string(zero), "review_round") {
		t.Errorf("expected review_round omitted when zero, got %s", zero)
	}
}

func TestSession_AddReply_StampsReviewRound(t *testing.T) {
	sess := NewTestSession(t)
	sess.Files[0].Comments = []Comment{{ID: "c1", ReviewRound: 1}}
	sess.ReviewRound = 3

	r, ok := sess.AddReply("plan.md", "c1", "reply body", "alice")
	if !ok {
		t.Fatal("AddReply returned !ok")
	}
	if r.ReviewRound != 3 {
		t.Errorf("expected reply ReviewRound=3, got %d", r.ReviewRound)
	}
	if got := sess.Files[0].Comments[0].Replies[0].ReviewRound; got != 3 {
		t.Errorf("persisted reply round=%d, want 3", got)
	}
}

func TestSession_AddReviewCommentReply_StampsReviewRound(t *testing.T) {
	sess := NewTestSession(t)
	sess.ReviewRound = 5
	parent := sess.AddReviewComment("parent body", "alice")

	r, ok := sess.AddReviewCommentReply(parent.ID, "reply", "alice")
	if !ok {
		t.Fatal("AddReviewCommentReply returned !ok")
	}
	if r.ReviewRound != 5 {
		t.Errorf("expected reply ReviewRound=5, got %d", r.ReviewRound)
	}
}
