package server

import (
	"slices"
	"testing"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
)

func TestPublishedComments(t *testing.T) {
	files := map[string]session.ReviewSnapshotFile{
		"a.go": {Path: "a.go", ContentID: "current"},
		"b.go": {Path: "b.go", ContentID: "current", OldPath: "old.go"},
	}
	reviewComments := []session.Comment{{ID: "general", Body: "Overall"}}
	fileComments := map[string][]session.Comment{
		"b.go": {{ID: "outdated", Body: "Old text", ContentID: "earlier", Source: "rule", Verdict: "confirmed", Replies: []session.Reply{
			{ID: "human", Body: "Mine", AuthorKind: "human"},
			{ID: "legacy", Body: "Unknown author"},
		}}},
		"a.go": {{ID: "finding", Body: "From the agent", AuthorKind: "agent", ContentID: "current", Replies: []session.Reply{
			{ID: "agent", Body: "Agent again", AuthorKind: "agent"},
			{ID: "human", Body: "Answer", AuthorKind: "human"},
		}}},
		"/route": {{ID: "pin", Body: "Move this", DOMAnchor: &session.DOMAnchor{Pathname: "/route", CSSSelector: "#save"},
			PinCaptures:      []session.PinCapture{{ID: "capture", Round: 1, Original: &session.PinScreenshot{File: "a.png"}, Current: &session.PinScreenshot{File: "b.png"}}},
			RelatedThreadIDs: []string{"general"},
			Replies:          []session.Reply{{ID: "human", Body: "And this", AuthorKind: "human"}},
		}},
	}

	published := (&Server{}).publishedComments(reviewComments, fileComments, files, 1, nil)

	byID := map[string]feedback.Comment{}
	var order []string
	for _, c := range published {
		byID[c.ID] = c
		order = append(order, c.ID)
	}
	if want := []string{"general", "pin", "reply:pin:human", "reply:finding:human", "outdated", "reply:outdated:human"}; !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}

	if c := byID["outdated"]; !c.Outdated || c.OldPath != "old.go" || c.Source != "rule" {
		t.Errorf("outdated comment = %+v", c)
	}
	if c := byID["reply:outdated:human"]; c.ParentID != "outdated" || c.Path != "b.go" || c.Source != "" || c.Verdict != "" {
		t.Errorf("a reply keeps the location but not the provenance: %+v", c)
	}
	if c := byID["reply:finding:human"]; c.Outdated || c.Body != "Answer" {
		t.Errorf("reply to the agent = %+v", c)
	}
	pin, reply := byID["pin"], byID["reply:pin:human"]
	if pin.Path != "" || pin.Pin == nil || len(pin.Pin.Captures) != 1 || len(pin.RelatedThreadIDs) != 1 {
		t.Errorf("pin = %+v", pin)
	}
	if reply.Pin == nil || reply.Pin.Selector != "#save" || len(reply.Pin.Captures) != 0 || reply.RelatedThreadIDs != nil {
		t.Errorf("a reply to a pin repeats its evidence: %+v", reply)
	}
}
