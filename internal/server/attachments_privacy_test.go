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

func TestAttachmentGetRefusesOtherSites(t *testing.T) {
	s, _ := pinServer(t)
	file := savedShot(t, s)
	for _, tc := range []struct {
		site string
		want int
	}{
		{"", http.StatusOK},
		{"same-origin", http.StatusOK},
		{"none", http.StatusOK},
		{"same-site", http.StatusForbidden},
		{"cross-site", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/attachments/"+file, nil)
		if tc.site != "" {
			req.Header.Set("Sec-Fetch-Site", tc.site)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("Sec-Fetch-Site %q = %d, want %d", tc.site, rec.Code, tc.want)
		}
		if tc.want == http.StatusOK {
			if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
				t.Errorf("Sec-Fetch-Site %q Cache-Control = %q", tc.site, got)
			}
			if rec.Body.Len() != len(pngBytes) {
				t.Errorf("Sec-Fetch-Site %q served %d bytes", tc.site, rec.Body.Len())
			}
		} else if rec.Body.Len() == len(pngBytes) {
			t.Errorf("Sec-Fetch-Site %q leaked the image", tc.site)
		}
	}
}

func TestDeletedPinKeepsItsScreenshotWhileRestorable(t *testing.T) {
	s, sess := pinServer(t)
	file := savedShot(t, s)
	other := savedShot(t, s)
	rec := postPin(s, pinBody("Pay button", "#pay", shotJSON(file)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("pin = %d %s", rec.Code, rec.Body)
	}
	var c session.Comment
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	request := func(method, url string) int {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, url, nil))
		return w.Code
	}
	attachment := filepath.Join(session.ReviewPathsFor(s.reviewPath).Attachments, file)
	if code := request(http.MethodDelete, "/api/comment/"+c.ID+"?path=%2F"); code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
	if _, err := os.Stat(attachment); err != nil {
		t.Fatalf("screenshot of a restorable pin removed: %v", err)
	}
	if code := request(http.MethodPost, "/api/comment/"+c.ID+"/restore?path=%2F"); code != http.StatusOK {
		t.Fatalf("restore = %d", code)
	}
	sess.ForgetDeletedComments()
	if _, err := os.Stat(attachment); err != nil {
		t.Fatalf("screenshot of a restored pin removed: %v", err)
	}
	if code := request(http.MethodDelete, "/api/comment/"+c.ID+"?path=%2F"); code != http.StatusOK {
		t.Fatalf("delete again = %d", code)
	}
	sess.ForgetDeletedComments()
	if _, err := os.Stat(attachment); !os.IsNotExist(err) {
		t.Errorf("screenshot kept after the pin was forgotten: %v", err)
	}
	if code := request(http.MethodPost, "/api/comment/"+c.ID+"/restore?path=%2F"); code != http.StatusNotFound {
		t.Errorf("restore after forgetting = %d, want 404", code)
	}
	if _, err := os.Stat(filepath.Join(session.ReviewPathsFor(s.reviewPath).Attachments, other)); err != nil {
		t.Errorf("unrelated attachment removed: %v", err)
	}
}

func TestBaseBranchBodyLimit(t *testing.T) {
	s, _ := newTestServer(t)
	body := `{"base_branch":"` + strings.Repeat("a", 1<<20) + `"}`
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/base-branch", strings.NewReader(body)))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("1 MB base-branch body = %d, want 413", rec.Code)
	}
}
