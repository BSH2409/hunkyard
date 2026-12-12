package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func checklistCLIDaemon(t *testing.T, received *[]session.ReviewChecklistItem) string {
	t.Helper()
	home := t.TempDir()
	testutil.SetHome(t, home)
	t.Setenv("HUNKYARD_OWNER_ID", "claude:synthetic")
	key := "0123456789ab"
	owner, err := feedback.OpenOwner(filepath.Join(home, ".hunkyard"), key, feedback.CurrentIdentity())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/owner/challenge" {
			var request struct {
				Nonce string `json:"nonce"`
			}
			_ = json.NewDecoder(r.Body).Decode(&request)
			proof, _ := owner.Proof(request.Nonce, key, "generation")
			_ = json.NewEncoder(w).Encode(map[string]string{"proof": proof})
			return
		}
		if owner.Verify(r.Header.Get(feedback.OwnerHeader)) != nil || r.URL.Path != "/api/feedback/checklist" || r.Method != http.MethodPut {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(received); err != nil {
			t.Errorf("decode checklist: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"updated":true}`)
	}))
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	if err := daemon.WriteSessionFile(key, daemon.SessionEntry{Host: u.Hostname(), Port: port, StartedAt: "generation"}); err != nil {
		t.Fatal(err)
	}
	return key
}

func TestChecklistCLIReplacesFromFileAndStdin(t *testing.T) {
	wantFile := []session.ReviewChecklistItem{{ID: "pay", Title: "Check payment", Route: "/?state=payment"}}
	var received []session.ReviewChecklistItem
	key := checklistCLIDaemon(t, &received)
	data, _ := json.Marshal(wantFile)
	path := filepath.Join(t.TempDir(), "checklist.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := checklistCommand(context.Background(), []string{"--session", key, "--file", path}, &output); err != nil {
		t.Fatal(err)
	}
	if len(received) != 1 || received[0] != wantFile[0] {
		t.Fatalf("file checklist = %+v", received)
	}

	oldStdin := os.Stdin
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte(`[]`)); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	os.Stdin = reader
	t.Cleanup(func() { os.Stdin = oldStdin; _ = reader.Close() })
	if err := checklistCommand(context.Background(), []string{"--session", key, "--file", "-"}, &output); err != nil {
		t.Fatal(err)
	}
	if received == nil || len(received) != 0 {
		t.Fatalf("stdin checklist = %+v, want explicit empty array", received)
	}
}

func TestChecklistCLIRejectsBadInputBeforeDaemonRequest(t *testing.T) {
	var received []session.ReviewChecklistItem
	key := checklistCLIDaemon(t, &received)
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte(`null`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := checklistCommand(context.Background(), []string{"--session", key, "--file", path}, io.Discard)
	var exit clicmd.ExitError
	if !errors.As(err, &exit) || exit.Code != 2 {
		t.Fatalf("err = %v, want usage error", err)
	}
}
