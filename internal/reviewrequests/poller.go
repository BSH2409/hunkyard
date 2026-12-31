package reviewrequests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/tools"
)

const (
	pollTimeout = 2 * time.Minute
	// GitHub's search can show a request a few minutes late.
	pollOverlap = 10 * time.Minute
)

type pollState struct {
	Accounts map[string]accountState `json:"accounts"`
	// SignedOut are the logins that the worker still has to tell the user about.
	SignedOut []string `json:"signed_out,omitempty"`
	// AgentProblem is what the user was last told about the agent, until it works.
	AgentProblem string    `json:"agent_problem,omitempty"`
	CleanedAt    time.Time `json:"cleaned_at,omitzero"`
}

type accountState struct {
	StartedAt   time.Time `json:"started_at"`
	PolledAt    time.Time `json:"polled_at,omitzero"`
	IsSignedOut bool      `json:"is_signed_out,omitempty"`
}

func pollStateFile(home string) string { return filepath.Join(folderIn(home), "poller.json") }

func readPollState(home string) (pollState, error) {
	state := pollState{Accounts: map[string]accountState{}}
	data, err := atomicfile.ReadFile(pollStateFile(home))
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("reading poller.json: %w", err)
	}
	return state, nil
}

func changePollState(home string, change func(*pollState)) error {
	unlock, err := store{home}.lock()
	if err != nil {
		return err
	}
	defer unlock()
	state, err := readPollState(home)
	if err != nil {
		return err
	}
	change(&state)
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(folderIn(home), 0o700); err != nil {
		return err
	}
	return atomicfile.Replace(pollStateFile(home), data, 0o600)
}

// signOut has the worker tell the user, once, that gh lost the login.
// The state does not have a new login yet, so watched comes from the caller.
func (s *pollState) signOut(login string, watched accountState) {
	if !watched.IsSignedOut {
		s.SignedOut = append(s.SignedOut, login)
	}
	watched.IsSignedOut = true
	s.Accounts[login] = watched
}

// CountFrom makes requests count from now on.
func CountFrom(home string, logins []string, now time.Time) error {
	return changePollState(home, func(state *pollState) {
		state.Accounts, state.SignedOut = map[string]accountState{}, nil
		for _, login := range logins {
			state.Accounts[login] = accountState{StartedAt: now}
		}
	})
}

func pollLock(home string) string {
	return filepath.Join(home, ".hunkyard", "locks", "review-requests-poll.lock")
}

// Poll records what somebody asked since the last poll, and reports whether the
// worker has something to do.
func Poll(ctx context.Context, home string, now time.Time) (bool, error) {
	unlock, err := config.TryLockFile(pollLock(home))
	if err != nil || unlock == nil {
		return false, err
	}
	defer unlock()
	cleanErr := cleanDaily(ctx, home, now)
	if !preferences.IsNetworkUp() {
		return false, cleanErr
	}
	switches, err := tools.Read(tools.File(home))
	if err != nil {
		return false, err
	}
	if !switches.IsOn(tools.Claude, tools.ReviewRequests) {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	failures := []error{cleanErr}
	for _, login := range switches.List(tools.ReviewAccounts) {
		if err := pollAccount(ctx, home, login, switches, now); err != nil && !errors.Is(err, errOffline) {
			failures = append(failures, fmt.Errorf("%s: %w", login, err))
		}
	}
	state, err := readPollState(home)
	if err != nil {
		return false, errors.Join(append(failures, err)...)
	}
	due, err := store{home}.due(now)
	return len(due) > 0 || len(state.SignedOut) > 0, errors.Join(append(failures, err)...)
}

func pollAccount(ctx context.Context, home, login string, switches tools.Switches, now time.Time) error {
	state, err := readPollState(home)
	if err != nil {
		return err
	}
	watched, isKnown := state.Accounts[login]
	if !isKnown {
		watched.StartedAt = now
	}
	since := watched.PolledAt.Add(-pollOverlap)
	if since.Before(watched.StartedAt) {
		since = watched.StartedAt
	}
	requests, err := requestsFor(ctx, login, since, switches)
	if errors.Is(err, errSignedOut) {
		return changePollState(home, func(state *pollState) { state.signOut(login, watched) })
	}
	if err != nil {
		return err
	}
	for _, request := range requests {
		if err := (store{home}).update(request.Repository, request.Number, func(record *Record) { record.add(request, now) }); err != nil {
			return err
		}
	}
	return changePollState(home, func(state *pollState) {
		watched.PolledAt, watched.IsSignedOut = now, false
		state.Accounts[login] = watched
		state.SignedOut = slices.DeleteFunc(state.SignedOut, func(signedOut string) bool { return signedOut == login })
	})
}

func requestsFor(ctx context.Context, login string, since time.Time, switches tools.Switches) ([]Request, error) {
	signedIn, err := signIn(ctx, login)
	if err != nil {
		return nil, err
	}
	return signedIn.requests(ctx, since, switches.List(tools.ReviewRepositories), switches.List(tools.ReviewAccounts))
}
