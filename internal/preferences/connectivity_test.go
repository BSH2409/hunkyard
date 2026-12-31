package preferences

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func setNetwork(t *testing.T, up bool) {
	t.Helper()
	previous := IsNetworkUp
	IsNetworkUp = func() bool { return up }
	t.Cleanup(func() { IsNetworkUp = previous })
}

func setSlept(t *testing.T, slept bool) {
	t.Helper()
	previous := HasSleptSince
	HasSleptSince = func(time.Time) bool { return slept }
	t.Cleanup(func() { HasSleptSince = previous })
}

func TestAutoPolishRetriesSoonAfterGoingOfflineSleepingOrALoginFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		exit      error
		slept     bool
		wantClass string
		wantNext  string
		wantRetry bool
	}{
		{"the CLI cannot reach its service", errors.New("exit status 1: getaddrinfo ENOTFOUND api.anthropic.com"), false, "offline", "2026-08-20T10:30:00Z", true},
		{"the connection is cut", errors.New("exit status 1: API Error: Connection dropped (ECONNRESET)"), false, "offline", "2026-08-20T10:30:00Z", true},
		{"the machine slept during the call", errors.New("exit status 1: stream closed"), true, "suspended", "2026-08-20T10:30:00Z", true},
		{"a login failure the machine slept through", errors.New("exit status 1: 401 Unauthorized"), true, "auth_failed", "2026-08-20T10:30:00Z", true},
		{"an ordinary failure", errors.New("exit status 1: stream closed"), false, "command_failed", "2026-08-21T09:00:00Z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := polishStore(t)
			now := movableClock(s, autoPolishStart)
			fakeLookPath(t, "claude")
			setSlept(t, tc.slept)
			calls := 0
			fakeAdvice(t, func(context.Context, []string, []string, string, []byte) (io.Reader, func() error, error) {
				calls++
				*now = now.Add(time.Hour)
				return strings.NewReader(""), func() error { return tc.exit }, nil
			})
			report := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{})
			if report["status"] != "failed" || report["error_class"] != tc.wantClass || report["next_polish_at"] != tc.wantNext {
				t.Fatalf("report %v", report)
			}
			*now = now.Add(jobRetryDelay - time.Minute)
			if early := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{}); calls != 1 {
				t.Fatalf("retried before %v had passed since the failure: %v", jobRetryDelay, early)
			}
			*now = now.Add(time.Minute)
			again := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{})
			if retried := calls == 2; retried != tc.wantRetry {
				t.Fatalf("retried after %v: %v (%v)", jobRetryDelay, retried, again)
			}
		})
	}
}

func TestAutoPolishWaitsForTheNetworkWithoutUsingItsSlot(t *testing.T) {
	s, _, _ := polishStore(t)
	movableClock(s, autoPolishStart)
	fakeLookPath(t, "claude")
	fakeAdvice(t, noModelCall(t))
	setNetwork(t, false)
	report := s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{})
	if report["status"] != "skipped" || report["reason"] != "offline" {
		t.Fatalf("report %v", report)
	}
	if run := s.lastAutoPolish(); run.NextPolishAt != "" || run.Outcome != "" {
		t.Errorf("an offline skip changed the schedule: %+v", run)
	}
	if failed := activityKinds(t, s, activityPolishFailed); len(failed) != 0 {
		t.Errorf("an offline skip was logged as a failure: %+v", failed)
	}
}

func TestAutomaticMaintenanceNamesOfflineAndSleepFailures(t *testing.T) {
	for _, tc := range []struct {
		name       string
		network    bool
		slept      bool
		output     string
		wantStatus string
		wantClass  string
		wantCalls  int
	}{
		{"no network before the run", false, false, "", "skipped", "", 0},
		{"the CLI cannot reach its service", true, false, "API Error: Connection error.", "failed", "offline", 1},
		{"the machine slept during the call", true, true, "", "failed", "suspended", 1},
		{"a login failure the machine slept through", true, true, "401 Unauthorized", "failed", "auth_failed", 1},
		{"an ordinary failure", true, false, "something broke", "failed", "command_failed", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := storeWithPending(t)
			setNetwork(t, tc.network)
			setSlept(t, tc.slept)
			calls := 0
			runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
				calls++
				return []byte(tc.output), errors.New("exit status 1")
			}
			result, err := s.runAutomaticMaintenance(context.Background(), claudeMaintenance, false, runner)
			if err != nil || result["status"] != tc.wantStatus || calls != tc.wantCalls {
				t.Fatalf("result %v err %v calls %d", result, err, calls)
			}
			if run := s.lastMaintenanceRun(); run.ErrorClass != tc.wantClass {
				t.Errorf("recorded %q, want %q", run.ErrorClass, tc.wantClass)
			}
		})
	}
}

func TestGradingWaitsForTheNetworkWithItsQueue(t *testing.T) {
	s := testStore(t)
	s.queueGradingSample(gradingSample{Language: "go", Path: "main.go", Text: "x := 1", Fresh: []string{"rule_a"}})
	setNetwork(t, false)
	result := s.gradeWaitingSamples(context.Background(), claudeSet)
	if result["status"] != "skipped" || result["reason"] != "offline" {
		t.Fatalf("result %v", result)
	}
	if queued := len(s.loadGradingQueue()); queued != 1 {
		t.Errorf("queue holds %d samples, want 1", queued)
	}
}

func TestStatuslineShowsRetryingForOfflineAndSleepFailures(t *testing.T) {
	for _, tc := range []struct {
		failed      string
		maintenance string
		polish      string
	}{
		{"offline", "retrying", " · polish retrying"},
		{"suspended", "retrying", " · polish retrying"},
		{"timeout", "failed", " · polish failed"},
	} {
		schedule := runSchedule{Maintenance: jobTiming{Failed: tc.failed}, Polish: jobTiming{Failed: tc.failed, State: timingDue}}
		maintenance, polish := schedule.statuslineParts()
		if maintenance != tc.maintenance || polish != tc.polish {
			t.Errorf("%s: %q %q", tc.failed, maintenance, polish)
		}
	}
}
