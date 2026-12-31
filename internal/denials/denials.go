// Package denials keeps the tool calls Hunkyard's guards refused, and lets the
// user allow one of them once.
package denials

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
)

const (
	keptFor = 24 * time.Hour
	// AllowedFor is how long the agent has to repeat an allowed call.
	AllowedFor = 10 * time.Minute
)

// A denial's ID is a digest of the refused call, so its text is not stored.
type denial struct {
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expires_at"`
	IsAllowed bool      `json:"allowed,omitempty"`
	// UsedBy is the call the user's permission went to. The other guard passes
	// that call too, or the two would refuse one command in turn forever.
	UsedBy string `json:"used_by,omitempty"`
}

// DenyUnlessAllowed refuses the call, or lets it through when the user allowed it. subject is
// what the call must repeat for that: its command, or the file it reads.
func DenyUnlessAllowed(home string, call toolhooks.Call, subject, reason string) (toolhooks.Reply, error) {
	digest := sha256.Sum256([]byte(strings.Join([]string{call.Session, call.Cwd, call.Tool, subject}, "\x00")))
	id := hex.EncodeToString(digest[:])[:12]
	isAllowed := false
	err := update(home, func(kept []denial) ([]denial, error) {
		at := slices.IndexFunc(kept, func(known denial) bool { return known.ID == id })
		if at >= 0 && kept[at].IsAllowed && (kept[at].UsedBy == "" || kept[at].UsedBy == call.ToolUseID) {
			isAllowed = true
			kept[at].UsedBy = call.ToolUseID
			if call.ToolUseID == "" {
				kept = slices.Delete(kept, at, at+1)
			}
			return kept, nil
		}
		refused := denial{ID: id, ExpiresAt: time.Now().Add(keptFor)}
		if at >= 0 {
			kept[at] = refused
			return kept, nil
		}
		return append(kept, refused), nil
	})
	if err != nil || isAllowed {
		return toolhooks.Reply{}, err
	}
	return toolhooks.Reply{Denied: &toolhooks.Denial{ID: id, Reason: reason}}, nil
}

// Allow lets the refused call through once.
func Allow(home, id string) error {
	return update(home, func(kept []denial) ([]denial, error) {
		at := slices.IndexFunc(kept, func(known denial) bool { return known.ID == id })
		if at < 0 {
			return nil, fmt.Errorf("no blocked call has the ID %s; it may be older than a day", id)
		}
		kept[at] = denial{ID: id, ExpiresAt: time.Now().Add(AllowedFor), IsAllowed: true}
		return kept, nil
	})
}

func update(home string, change func(kept []denial) ([]denial, error)) error {
	folder := filepath.Join(home, ".hunkyard", "tools")
	unlock, err := config.LockFile(filepath.Join(folder, "denials.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	file := filepath.Join(folder, "denials.json")
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var kept []denial
	if json.Unmarshal(data, &kept) != nil {
		// A damaged file only loses permissions the user can give again.
		kept = nil
	}
	now := time.Now()
	kept, err = change(slices.DeleteFunc(kept, func(known denial) bool { return !now.Before(known.ExpiresAt) }))
	if err != nil {
		return err
	}
	if data, err = json.Marshal(kept); err != nil {
		return err
	}
	return atomicfile.Replace(file, append(data, '\n'), 0o600)
}
