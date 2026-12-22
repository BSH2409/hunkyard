package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRestoreRoutes(t *testing.T) {
	s, sess := newTestServer(t)
	comment, _ := sess.AddComment("test.md", 1, 1, "", "on a line", "", "Ann")
	reply, _ := sess.AddReply("test.md", comment.ID, "answer", "Bea")
	thread := sess.AddReviewComment("overall", "Ann")
	threadReply, _ := sess.AddReviewCommentReply(thread.ID, "agreed", "Bea")

	request := func(method, url string) int {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, url, nil))
		return w.Code
	}
	for _, tc := range []struct{ name, url, query string }{
		{"reply", "/api/comment/" + comment.ID + "/replies/" + reply.ID, "?path=test.md"},
		{"comment", "/api/comment/" + comment.ID, "?path=test.md"},
		{"review reply", "/api/review-comment/" + thread.ID + "/replies/" + threadReply.ID, ""},
		{"review comment", "/api/review-comment/" + thread.ID, ""},
	} {
		if code := request(http.MethodDelete, tc.url+tc.query); code >= 300 {
			t.Fatalf("%s: delete = %d", tc.name, code)
		}
		if code := request(http.MethodGet, tc.url+"/restore"+tc.query); code != http.StatusMethodNotAllowed {
			t.Errorf("%s: GET restore = %d, want 405", tc.name, code)
		}
		events := sess.Subscribe()
		if code := request(http.MethodPost, tc.url+"/restore"+tc.query); code != http.StatusOK {
			t.Fatalf("%s: restore = %d", tc.name, code)
		}
		if event := <-events; event.Type != "comments-changed" {
			t.Errorf("%s: event = %q", tc.name, event.Type)
		}
		sess.Unsubscribe(events)
		if code := request(http.MethodPost, tc.url+"/restore"+tc.query); code != http.StatusNotFound {
			t.Errorf("%s: second restore = %d, want 404", tc.name, code)
		}
	}
	if got := sess.GetComments("test.md"); len(got) != 1 || len(got[0].Replies) != 1 {
		t.Errorf("file comments = %+v", got)
	}
	if got := sess.GetReviewComments(); len(got) != 1 || len(got[0].Replies) != 1 {
		t.Errorf("review comments = %+v", got)
	}
}
