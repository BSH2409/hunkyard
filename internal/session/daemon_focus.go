package session

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"time"

	"github.com/BSH2409/hunkyard/internal/daemon"
)

var probeDaemonFocusFn = probeDaemonFocusReal

func ProbeDaemonFocus() *Focus {
	return probeDaemonFocusFn()
}

// It avoids inheriting focus metadata from a sibling review in the same cwd.
func ProbeDaemonFocusForSession(entry daemon.SessionEntry) *Focus {
	return fetchSessionFocus(&http.Client{Timeout: 2 * time.Second}, entry.Host, entry.Port)
}

func SetProbeDaemonFocusFnForTest(fn func() *Focus) (restore func()) {
	prev := probeDaemonFocusFn
	if fn == nil {
		probeDaemonFocusFn = func() *Focus { return nil }
	} else {
		probeDaemonFocusFn = fn
	}
	return func() { probeDaemonFocusFn = prev }
}

func probeDaemonFocusReal() *Focus {
	cwd, err := daemon.ResolvedCWD()
	if err != nil {
		return nil
	}
	sessions, _ := daemon.ListSessionsForCWD(cwd)
	if len(sessions) == 0 {
		return nil
	}
	client := &http.Client{Timeout: 2 * time.Second}
	var rangeFoci []*Focus
	var workingFoci []*Focus
	for _, sess := range sessions {
		f := fetchSessionFocus(client, sess.Host, sess.Port)
		if f == nil {
			continue
		}
		if f.Kind == FocusRange {
			rangeFoci = append(rangeFoci, f)
		} else {
			workingFoci = append(workingFoci, f)
		}
	}
	if len(rangeFoci) == 1 {
		return rangeFoci[0]
	}
	if len(rangeFoci) > 1 {
		return nil
	}
	if len(workingFoci) == 1 {
		return workingFoci[0]
	}
	return nil
}

func fetchSessionFocus(client *http.Client, host string, port int) *Focus {
	running := fetchRunningReview(client, host, port)
	if running == nil {
		return nil
	}
	return running.Focus
}

type RunningReview struct {
	Focus   *Focus   `json:"focus"`
	Branch  string   `json:"branch"`
	BaseRef string   `json:"base_ref"`
	Round   int      `json:"review_round"`
	Root    string   `json:"cwd"`
	CWD     string   `json:"-"`
	Args    []string `json:"-"`
}

func FindRunningReview(identity string) *RunningReview {
	sessions, _ := daemon.ListAllSessions()
	for _, entry := range sessions {
		if filepath.Clean(entry.ReviewPath) != filepath.Clean(identity) {
			continue
		}
		running := fetchRunningReview(&http.Client{Timeout: 2 * time.Second}, entry.Host, entry.Port)
		if running == nil {
			running = &RunningReview{}
		}
		running.CWD, running.Args = entry.CWD, entry.Args
		return running
	}
	return nil
}

func fetchRunningReview(client *http.Client, host string, port int) *RunningReview {
	base := (daemon.SessionEntry{Host: host, Port: port}).ConnURL()
	resp, err := client.Get(base + "/api/session")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var running RunningReview
	if err := json.NewDecoder(resp.Body).Decode(&running); err != nil {
		return nil
	}
	return &running
}

func ResolvePullScope(cj *HunkyardJSON) InheritedScope {
	if focus := ProbeDaemonFocus(); focus != nil && focus.Kind == FocusRange {
		return InheritedScope{
			HeadSHA:      focus.HeadSHA,
			BaseSHA:      focus.BaseSHA,
			Forge:        focus.Forge,
			ChangeNumber: focus.ChangeNumber,
			DiffScope:    "layer",
		}
	}
	if cj != nil && cj.ActiveDiffScope != "" {
		return InheritedScope{DiffScope: "layer"}
	}
	return InheritedScope{}
}
