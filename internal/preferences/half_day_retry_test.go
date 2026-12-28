package preferences

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

var halfDayStart = time.Date(2026, 12, 18, 9, 0, 0, 0, time.Local)

func TestIntentModelJobRetriesWithinItsHalfDayAfterGoingOfflineOrSleeping(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	global := config.Config{PreferencesPackShadow: []string{packShadowIntentModel}}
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
			s.logIntentPrompt("/work/shop", "", "session", "the totals look off", "", "", nil, nil, nil)
			calls := 0
			runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
				calls++
				return []byte(tc.output), errors.New("exit status 1")
			}
			s.runIntentModelJob(context.Background(), global, false, runner)
			if class := s.lastIntentModelRun().ErrorClass; class != tc.wantClass {
				t.Fatalf("recorded %q, want %q", class, tc.wantClass)
			}
			if tc.network {
				*now = now.Add(jobRetryDelay - time.Minute)
				if s.intentModelJobDue(global) {
					t.Fatalf("due again before %v had passed", jobRetryDelay)
				}
			}
			*now = now.Add(time.Minute)
			if due := s.intentModelJobDue(global); due != tc.wantRetry {
				t.Fatalf("due within the half day = %v, want %v", due, tc.wantRetry)
			}
		})
	}
}

func TestGradingRetriesWithinItsHalfDayAfterGoingOfflineOrSleeping(t *testing.T) {
	for _, tc := range []struct {
		name      string
		network   bool
		slept     bool
		exit      error
		wantClass string
		wantRetry bool
	}{
		{name: "no network before the run", network: false, wantRetry: true},
		{name: "the CLI cannot reach its service", network: true, exit: errors.New("exit status 1: getaddrinfo ENOTFOUND"), wantClass: "offline", wantRetry: true},
		{name: "the machine slept during the call", network: true, slept: true, exit: errors.New("exit status 1: stream closed"), wantClass: "suspended", wantRetry: true},
		{name: "an ordinary failure", network: true, exit: errors.New("exit status 1: stream closed"), wantClass: "command_failed", wantRetry: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeLookPath(t, "claude")
			setNetwork(t, tc.network)
			setSlept(t, tc.slept)
			fakeAdvice(t, func(context.Context, []string, []string, string, []byte) (io.Reader, func() error, error) {
				return strings.NewReader(""), func() error { return tc.exit }, nil
			})
			s := trialStore(t)
			now := movableClock(s, halfDayStart)
			s.queueGradingSample(gradingSample{Language: "go", Path: "a.go", Text: "x := 1", Fresh: []string{packRuleID("shared-tidy", "r01")}})
			result := s.gradeWaitingSamples(context.Background(), claudeSet, false)
			if tc.wantClass != "" && result["error_class"] != tc.wantClass {
				t.Fatalf("result %v, want %s", result, tc.wantClass)
			}
			if tc.network {
				*now = now.Add(jobRetryDelay - time.Minute)
				if s.gradingDue() {
					t.Fatalf("due again before %v had passed", jobRetryDelay)
				}
			}
			*now = now.Add(time.Minute)
			if due := s.gradingDue(); due != tc.wantRetry {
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
	global := config.Config{PreferencesMaintenance: config.PreferencesMaintenance{Host: "claude", Polish: polishOn}, PreferencesAdviser: claudeSet}
	result, err := s.runAutoJobs(context.Background(), autoJobRequest{global: global, runner: noMaintenance(t)})
	if err != nil || result["status"] != "skipped" || result["reason"] != "offline" {
		t.Fatalf("maintenance %v err %v", result, err)
	}
	if polish := record(result["polish"]); polish["reason"] != "offline" {
		t.Fatalf("polish %v, want its own offline skip", polish)
	}
}
