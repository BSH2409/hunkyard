package preferences

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

const newerStoreText = `This preference store was upgraded by Hunkyard v9.0.0 (format 99). Run "hunkyard update".`

func newerFormatStore(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	if _, err := s.commitGeneration(emptyGeneration()); err != nil {
		t.Fatal(err)
	}
	writeStoreMarker(t, s, `{"format":99,"written_by":"v9.0.0"}`)
	return s
}

func hookEventResponse(t *testing.T, s *Store, event, payload string) map[string]any {
	t.Helper()
	var out bytes.Buffer
	if code := s.hook(event, strings.NewReader(payload), &out, &bytes.Buffer{}); code != 0 {
		t.Fatalf("hook exit %d", code)
	}
	response := map[string]any{}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil {
		t.Fatalf("hook output %q: %v", out.String(), err)
	}
	return response
}

func TestSessionStartOnNewerStore(t *testing.T) {
	s := newerFormatStore(t)
	response := hookEventResponse(t, s, "SessionStart", `{"session_id":"s1","cwd":"`+t.TempDir()+`","source":"startup"}`)
	if len(response) != 2 || response["continue"] != true || response["systemMessage"] != newerStoreText {
		t.Fatalf("response = %v", response)
	}
}

func TestPromptSubmitOnNewerStore(t *testing.T) {
	s := newerFormatStore(t)
	response := hookEventResponse(t, s, "UserPromptSubmit", `{"session_id":"s1","cwd":"`+t.TempDir()+`","prompt":"always use tabs"}`)
	if len(response) != 1 || response["continue"] != true {
		t.Fatalf("response = %v", response)
	}
}

func TestStatuslineOnNewerStore(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := newerFormatStore(t)
	var out bytes.Buffer
	if code := runStatusline([]string{"--root", s.config.Root}, strings.NewReader(""), &out); code != 0 {
		t.Fatalf("statusline exit %d", code)
	}
	if strings.TrimSpace(out.String()) != newerStoreText {
		t.Fatalf("statusline = %q", out.String())
	}
}
