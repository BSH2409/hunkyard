package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
)

func TestRetainedCaptureSurvivesReanchorAndPublishedAttachmentCleanup(t *testing.T) {
	s, sess := pinServer(t)
	original := savedShot(t, s)
	rec := postPin(s, pinBody("Pay button", "#pay", shotJSON(original)))
	var pin session.Comment
	if err := json.Unmarshal(rec.Body.Bytes(), &pin); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("create pin: %d %s (%v)", rec.Code, rec.Body, err)
	}
	request := retainPinCaptureRequest{
		OriginalFile: original,
		Round:        sess.GetReviewRound(),
		DOMAnchor:    pin.DOMAnchor,
		Current:      session.PinScreenshot{Width: 2, Height: 2, Viewport: pin.PinScreenshot.Viewport},
	}
	captureURL := "/api/comment/" + pin.ID + "/captures?path=%2F"
	postCapture := func(metadata retainPinCaptureRequest) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		data, err := json.Marshal(metadata)
		if err != nil {
			t.Fatal(err)
		}
		if err := form.WriteField("capture", string(data)); err != nil {
			t.Fatal(err)
		}
		file, err := form.CreateFormFile("file", "capture.png")
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(file, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
			t.Fatal(err)
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, captureURL, &body)
		r.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	stale := request
	stale.Round++
	if rejected := postCapture(stale); rejected.Code != http.StatusConflict {
		t.Fatalf("stale round = %d %s", rejected.Code, rejected.Body)
	}
	retained := postCapture(request)
	var capture session.PinCapture
	if err := json.Unmarshal(retained.Body.Bytes(), &capture); err != nil || retained.Code != http.StatusCreated {
		t.Fatalf("retain = %d %s (%v)", retained.Code, retained.Body, err)
	}
	duplicate := postCapture(request)
	var repeated session.PinCapture
	if err := json.Unmarshal(duplicate.Body.Bytes(), &repeated); err != nil || duplicate.Code != http.StatusOK || repeated.ID != capture.ID {
		t.Fatalf("repeat = %d %s (%v)", duplicate.Code, duplicate.Body, err)
	}
	dir := session.ReviewPathsFor(s.reviewPath).Attachments
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatalf("stale or duplicate uploads left extra attachments: %v (%v)", files, err)
	}

	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/comment/"+pin.ID+"?path=%2F",
		strings.NewReader(`{"dom_anchor":{"pathname":"/","css_selector":"#confirm"},"screenshot_status":"failed","screenshot_reason":"blank"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("re-anchor = %d %s", w.Code, w.Body)
	}
	got, _, _ := sess.FindCommentByID(pin.ID, "/")
	if len(got.PinCaptures) != 1 || got.PinCaptures[0].DOMAnchor.CSSSelector != "#pay" || got.PinCaptures[0].Original.File != original {
		t.Fatalf("re-anchor changed saved evidence: %+v", got.PinCaptures)
	}
	if _, err := os.Stat(filepath.Join(dir, original)); err != nil {
		t.Fatalf("re-anchor removed retained baseline: %v", err)
	}

	store, err := s.feedbackStore()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish("captures", feedback.Batch{
		Version: 1, ReviewID: "012345abcdef", SnapshotID: "snapshot_" + strings.Repeat("b", 64), Round: request.Round, Disposition: "comment",
		Comments: []feedback.Comment{{ID: pin.ID, Body: pin.Body, Pin: s.pinContext(got, request.Round, nil)}},
	}); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/comment/"+pin.ID+"?path=%2F", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", w.Code, w.Body)
	}
	for _, file := range []string{original, capture.Current.File} {
		if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
			t.Fatalf("deleted attachment in a published capture: %v", err)
		}
	}
}
