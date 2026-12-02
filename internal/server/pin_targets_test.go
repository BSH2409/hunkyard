package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/session"
)

func TestEditPinTargetsPreservesThreadAndRejectsStaleEdits(t *testing.T) {
	s, sess := pinServer(t)
	removedShot := savedShot(t, s)
	rec := postPin(s, pinBody("Compare both actions", "#pay", `,"additional_targets":[
		{"dom_anchor":{"pathname":"/","css_selector":"#cancel"}`+shotJSON(removedShot)+`},
		{"dom_anchor":{"pathname":"/details","css_selector":"#back"}}]`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var pin session.Comment
	if err := json.Unmarshal(rec.Body.Bytes(), &pin); err != nil {
		t.Fatal(err)
	}
	if _, ok := sess.AddReply("/", pin.ID, "Keep this reply", "reviewer"); !ok {
		t.Fatal("add reply failed")
	}
	if _, ok := sess.SetCommentResolved("/", pin.ID, true); !ok {
		t.Fatal("resolve failed")
	}

	url := "/api/comment/" + pin.ID + "/targets?path=%2F"
	put := func(edit pinTargetEdit) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(edit)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodPut, url, strings.NewReader(string(body))))
		return w
	}
	edit := pinTargetEdit{
		ExpectedIDs: []string{pin.AdditionalTargets[0].ID, pin.AdditionalTargets[1].ID},
		Targets: []session.PinTarget{
			{ID: pin.AdditionalTargets[1].ID},
			{DOMAnchor: session.DOMAnchor{Pathname: "/confirmation", CSSSelector: "#done"}},
		},
	}
	if res := put(edit); res.Code != http.StatusOK {
		t.Fatalf("edit = %d %s", res.Code, res.Body)
	}
	got, _, _ := sess.FindCommentByID(pin.ID, "/")
	if got.Body != pin.Body || got.PinNumber != pin.PinNumber || !got.Resolved || len(got.Replies) != 1 ||
		len(got.AdditionalTargets) != 2 || got.AdditionalTargets[0].ID != edit.Targets[0].ID ||
		got.AdditionalTargets[0].DOMAnchor.CSSSelector != "#back" || got.AdditionalTargets[1].ID == "" || got.AdditionalTargets[1].ID == edit.ExpectedIDs[0] {
		t.Fatalf("unexpected edited thread: %+v", got)
	}
	if res := put(edit); res.Code != http.StatusConflict {
		t.Fatalf("stale edit = %d %s", res.Code, res.Body)
	}
	if _, err := os.Stat(filepath.Join(session.ReviewPathsFor(s.reviewPath).Attachments, removedShot)); !os.IsNotExist(err) {
		t.Fatalf("unpublished screenshot remained: %v", err)
	}

	if res := put(pinTargetEdit{
		ExpectedIDs: []string{got.AdditionalTargets[0].ID, got.AdditionalTargets[1].ID},
		Targets:     []session.PinTarget{},
	}); res.Code != http.StatusOK {
		t.Fatalf("remove all secondary targets = %d %s", res.Code, res.Body)
	}
	got, _, _ = sess.FindCommentByID(pin.ID, "/")
	if len(got.AdditionalTargets) != 0 || got.DOMAnchor == nil || got.DOMAnchor.CSSSelector != "#pay" {
		t.Fatalf("primary target changed: %+v", got)
	}
}

func TestReanchorSecondaryTargetPreservesIDAndChecksAnchor(t *testing.T) {
	s, sess := pinServer(t)
	oldShot, newShot := savedShot(t, s), savedShot(t, s)
	created := postPin(s, pinBody("Compare both controls", "#pay", `,"additional_targets":[
		{"dom_anchor":{"pathname":"/details","css_selector":"#old"}`+shotJSON(oldShot)+`}]`))
	if created.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", created.Code, created.Body)
	}
	var pin session.Comment
	if err := json.Unmarshal(created.Body.Bytes(), &pin); err != nil {
		t.Fatal(err)
	}
	target := pin.AdditionalTargets[0]
	edit := pinTargetEdit{
		ExpectedIDs:     []string{target.ID},
		ExpectedAnchors: []session.DOMAnchor{target.DOMAnchor},
		Targets: []session.PinTarget{{
			ID:        target.ID,
			DOMAnchor: session.DOMAnchor{Pathname: "/details", CSSSelector: "#replacement"},
			PinShot:   session.PinShot{Screenshot: &session.PinScreenshot{File: newShot}},
		}},
	}
	body, err := json.Marshal(edit)
	if err != nil {
		t.Fatal(err)
	}
	put := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/comment/"+pin.ID+"/targets?path=%2F", strings.NewReader(string(body))))
		return w
	}
	if res := put(); res.Code != http.StatusOK {
		t.Fatalf("replace = %d %s", res.Code, res.Body)
	}
	saved, _, _ := sess.FindCommentByID(pin.ID, "/")
	replacement := saved.AdditionalTargets[0]
	if replacement.ID != target.ID || replacement.DOMAnchor.CSSSelector != "#replacement" || replacement.Screenshot == nil || replacement.Screenshot.File != newShot {
		t.Fatalf("unexpected replacement: %+v", replacement)
	}
	if res := put(); res.Code != http.StatusConflict {
		t.Fatalf("stale anchor was accepted: %d %s", res.Code, res.Body)
	}
	if _, err := os.Stat(filepath.Join(session.ReviewPathsFor(s.reviewPath).Attachments, oldShot)); !os.IsNotExist(err) {
		t.Fatalf("replaced screenshot remained: %v", err)
	}
}
