package denials

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
)

const secretCommand = "git reset --hard fixture"

func attempt(t *testing.T, home string, change func(*toolhooks.Call)) *toolhooks.Denial {
	t.Helper()
	call := toolhooks.Call{Host: tools.Codex, Session: "s1", Cwd: "/work", Tool: "Bash", ToolUseID: "t1"}
	if change != nil {
		change(&call)
	}
	reply, err := DenyUnlessAllowed(home, call, secretCommand, "discards uncommitted changes in 4 files")
	if err != nil {
		t.Fatal(err)
	}
	return reply.Denied
}

func allow(t *testing.T, home, id string) {
	t.Helper()
	if err := Allow(home, id); err != nil {
		t.Fatal(err)
	}
}

func TestPermissionIsForOneCallInItsSessionAndFolder(t *testing.T) {
	home := t.TempDir()
	refused := attempt(t, home, nil)
	if again := attempt(t, home, nil); again == nil || again.ID != refused.ID {
		t.Fatalf("the same call got another ID: %+v and %+v", refused, again)
	}
	allow(t, home, refused.ID)
	for name, change := range map[string]func(*toolhooks.Call){
		"session": func(call *toolhooks.Call) { call.Session = "s2" },
		"folder":  func(call *toolhooks.Call) { call.Cwd = "/other" },
		"tool":    func(call *toolhooks.Call) { call.Tool = "Monitor" },
	} {
		if attempt(t, home, change) == nil {
			t.Errorf("another %s used the permission", name)
		}
	}
	if attempt(t, home, nil) != nil {
		t.Error("the allowed call was refused")
	}
	if attempt(t, home, nil) != nil {
		t.Error("the second guard refused the call that the first let through")
	}
	if attempt(t, home, func(call *toolhooks.Call) { call.ToolUseID = "t2" }) == nil {
		t.Error("a second call used the permission")
	}
}

func TestPermissionWithoutACallID(t *testing.T) {
	home := t.TempDir()
	withoutID := func(call *toolhooks.Call) { call.ToolUseID = "" }
	allow(t, home, attempt(t, home, withoutID).ID)
	if attempt(t, home, withoutID) != nil || attempt(t, home, withoutID) == nil {
		t.Error("the permission did not cover exactly one call")
	}
}

func TestPermissionExpires(t *testing.T) {
	home := t.TempDir()
	id := attempt(t, home, nil).ID
	allow(t, home, id)
	file := filepath.Join(home, ".hunkyard", "tools", "denials.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "reset") {
		t.Errorf("the command is stored: %s", data)
	}
	var kept []denial
	if err := json.Unmarshal(data, &kept); err != nil || len(kept) != 1 {
		t.Fatalf("%s: %v", data, err)
	}
	if left := time.Until(kept[0].ExpiresAt); left > AllowedFor || left < AllowedFor-time.Minute {
		t.Errorf("the permission lasts %s", left)
	}
	kept[0].ExpiresAt = time.Now().Add(-time.Second)
	if data, err = json.Marshal(kept); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if Allow(home, id) == nil {
		t.Error("an expired denial was allowed")
	}
	if attempt(t, home, nil) == nil {
		t.Error("an expired permission let the call through")
	}
}

func TestDenialsArePrivateAndSurviveADamagedFile(t *testing.T) {
	home := t.TempDir()
	attempt(t, home, nil)
	folder := filepath.Join(home, ".hunkyard", "tools")
	file := filepath.Join(folder, "denials.json")
	if runtime.GOOS != "windows" {
		for name, want := range map[string]os.FileMode{folder: 0o700, file: 0o600} {
			if info, err := os.Stat(name); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: %v, %v", name, info.Mode(), err)
			}
		}
	}
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	allow(t, home, attempt(t, home, nil).ID)
	if Allow(home, "missing") == nil {
		t.Error("an unknown ID was allowed")
	}
}
