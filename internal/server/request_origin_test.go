package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSourceOf(t *testing.T) {
	const host = "192.168.1.5:5000"
	tests := []struct {
		name, site, origin string
		want               requestSource
	}{
		{"CLI", "", "", sourceNoPage},
		{"review page", "same-origin", "http://" + host, sourceReviewPage},
		{"other site", "cross-site", "", sourceOtherPage},
		{"another port on this machine", "same-site", "", sourceOtherPage},
		{"typed address", "none", "", sourceOtherPage},
		{"other site that claims this origin", "cross-site", "http://" + host, sourceOtherPage},
		{"plain HTTP, review page", "", "http://" + host, sourceReviewPage},
		{"plain HTTP, other site", "", "http://evil.example", sourceOtherPage},
		{"plain HTTP, another port", "", "http://192.168.1.5:8080", sourceOtherPage},
		{"plain HTTP, sandboxed page", "", "null", sourceOtherPage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/finish", nil)
			req.Host = host
			if tt.site != "" {
				req.Header.Set("Sec-Fetch-Site", tt.site)
			}
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			if got := sourceOf(req); got != tt.want {
				t.Errorf("sourceOf = %v, want %v", got, tt.want)
			}
			if got, want := crossOriginWrite(req), tt.want == sourceOtherPage; got != want {
				t.Errorf("crossOriginWrite = %v, want %v", got, want)
			}
			for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
				req.Method = method
				if crossOriginWrite(req) {
					t.Errorf("%s was refused", method)
				}
			}
		})
	}
}

func TestReviewOnALANAddressAcceptsOnlyItsOwnPage(t *testing.T) {
	s, sess := newTestServer(t)
	s.SetListenHost("0.0.0.0")
	post := func(path, origin, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Host = "192.168.1.5:5000"
		req.Header.Set("Content-Type", "text/plain")
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}
	const comment = `{"start_line":1,"end_line":1,"body":"note"}`
	before := len(sess.GetComments("test.md"))
	if w := post("/api/file/comments?path=test.md", "http://evil.example", comment); w.Code != http.StatusForbidden {
		t.Errorf("comment from another site = %d, want 403", w.Code)
	}
	if got := len(sess.GetComments("test.md")); got != before {
		t.Errorf("another site added a comment")
	}
	if w := post("/api/file/comments?path=test.md", "http://192.168.1.5:5000", comment); w.Code != http.StatusCreated {
		t.Errorf("comment from the review page = %d, want 201", w.Code)
	}
	// A page-only action gets past its origin check and fails on the key.
	if w := post("/api/inbox/resume", "http://192.168.1.5:5000", `{"key":"missing"}`); w.Code == http.StatusForbidden {
		t.Errorf("inbox resume from the review page was refused: %s", w.Body)
	}
}
