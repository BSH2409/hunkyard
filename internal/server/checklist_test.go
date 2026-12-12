package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
)

func TestReviewChecklistEndpointReplacement(t *testing.T) {
	s, sess, owner := askServer(t)
	sess.ReviewType = "live"
	events := sess.Subscribe()
	t.Cleanup(func() { sess.Unsubscribe(events) })
	ownerHeader := map[string]string{feedback.OwnerHeader: owner.Credential()}
	const checklistPath = "/api/feedback/checklist"

	if rec := serve(s, http.MethodPut, checklistPath, `[{"id":"payment","title":"Check payment flow","note":"Try a declined card","route":"/?state=declined"}]`, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("without owner = %d %s", rec.Code, rec.Body)
	}
	valid := `[{"id":"payment","title":"Check payment flow","note":"Try a declined card","route":"/?state=declined"}]`
	if rec := serve(s, http.MethodPut, checklistPath, valid, ownerHeader); rec.Code != http.StatusOK {
		t.Fatalf("replace = %d %s", rec.Code, rec.Body)
	}
	select {
	case event := <-events:
		if event.Type != "review-checklist-changed" {
			t.Fatalf("event = %q, want review-checklist-changed", event.Type)
		}
	default:
		t.Fatal("replacement did not notify open review clients")
	}
	var response struct {
		ReviewChecklist []session.ReviewChecklistItem `json:"review_checklist"`
	}
	if rec := serve(s, http.MethodGet, "/api/session", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("session = %d %s", rec.Code, rec.Body)
	} else if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || len(response.ReviewChecklist) != 1 || response.ReviewChecklist[0].Route != "/?state=declined" {
		t.Fatalf("session checklist = %+v, err = %v", response.ReviewChecklist, err)
	}
	if rec := serve(s, http.MethodDelete, "/api/comments", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("clear comments = %d %s", rec.Code, rec.Body)
	}
	if rec := serve(s, http.MethodGet, "/api/session", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("session after comments clear = %d %s", rec.Code, rec.Body)
	} else if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || len(response.ReviewChecklist) != 1 {
		t.Fatalf("comment clear removed checklist = %+v, err = %v", response.ReviewChecklist, err)
	}

	for _, body := range []string{"null", "", "{", `[{"id":"bad","title":"Bad route","route":"//outside.example"}]`, `[{"id":"bad","title":"Bad query","route":"/?view=%zz"}]`, `[{"id":"same","title":"One","route":"/one"},{"id":"same","title":"Two","route":"/two"}]`} {
		if rec := serve(s, http.MethodPut, checklistPath, body, ownerHeader); rec.Code != http.StatusBadRequest {
			t.Errorf("invalid replacement %q = %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := serve(s, http.MethodGet, "/api/session", "", nil); rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("session after invalid replacements = %d %s", rec.Code, rec.Body)
	} else if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || len(response.ReviewChecklist) != 1 {
		t.Fatalf("invalid replacement changed checklist = %+v, err = %v", response.ReviewChecklist, err)
	}
	if rec := serve(s, http.MethodPut, checklistPath, `[]`, ownerHeader); rec.Code != http.StatusOK {
		t.Fatalf("clear = %d %s", rec.Code, rec.Body)
	}
	if rec := serve(s, http.MethodGet, "/api/session", "", nil); rec.Code != http.StatusOK || rec.Body.String() == "" {
		t.Fatalf("session after clear = %d %s", rec.Code, rec.Body)
	} else if strings.Contains(rec.Body.String(), `"review_checklist"`) {
		t.Fatalf("empty checklist should be omitted, got %s", rec.Body)
	}
}
