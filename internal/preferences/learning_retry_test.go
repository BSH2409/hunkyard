package preferences

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

var halfDayStart = time.Date(2026, 12, 18, 9, 0, 0, 0, time.Local)

func TestLearningJobRetriesWithinItsHalfDayAfterGoingOfflineOrSleeping(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	global := learningConfig
	for _, tc := range []struct {
		name      string
		network   bool
		slept     bool
		output    string
		wantClass string
		wantRetry bool
	}{
		{name: "no network before the run", network: false, wantClass: "", wantRetry: true},
		{name: "the CLI cannot reach its service", network: true, output: "API Error: Connection error.", wantClass: "offline", wantRetry: true},
		{name: "the machine slept during the call", network: true, slept: true, output: "stream closed", wantClass: "suspended", wantRetry: true},
		{name: "an ordinary failure", network: true, output: "stream closed", wantClass: "command_failed", wantRetry: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeLookPath(t, "claude")
			setNetwork(t, tc.network)
			setSlept(t, tc.slept)
			s := testStore(t)
			s.hostKind = "claude"
			now := movableClock(s, halfDayStart)
			keepPrompt(s, "/work/shop", "the totals look off", nil)
			calls := 0
			runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
				calls++
				return []byte(tc.output), errors.New("exit status 1")
			}
			s.runLearningJob(context.Background(), global, false, runner)
			if class := s.lastLearningRun().ErrorClass; class != tc.wantClass {
				t.Fatalf("recorded %q, want %q", class, tc.wantClass)
			}
			if tc.network {
				*now = now.Add(jobRetryDelay - time.Minute)
				if s.learningJobDue(global) {
					t.Fatalf("due again before %v had passed", jobRetryDelay)
				}
			}
			*now = now.Add(time.Minute)
			if due := s.learningJobDue(global); due != tc.wantRetry {
				t.Fatalf("due within the half day = %v, want %v", due, tc.wantRetry)
			}
		})
	}
}

func TestOfflineMaintenanceLeavesPolishItsOwnNetworkCheck(t *testing.T) {
	s := storeWithPending(t)
	movableClock(s, autoPolishStart)
	fakeLookPath(t, "claude")
	setNetwork(t, false)
	noMaintenance := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
		t.Error("maintenance asked a model while offline")
		return nil, nil
	}
	global := config.Config{PreferencesMaintenance: config.PreferencesMaintenance{Host: "claude", Polish: polishOn}, PreferencesAdviser: claudeSet}
	result, err := s.runAutoJobs(context.Background(), autoJobRequest{global: global, runner: noMaintenance})
	if err != nil || result["status"] != "skipped" || result["reason"] != "offline" {
		t.Fatalf("maintenance %v err %v", result, err)
	}
	if polish := record(result["polish"]); polish["reason"] != "offline" {
		t.Fatalf("polish %v, want its own offline skip", polish)
	}
}
