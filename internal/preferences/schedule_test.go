package preferences

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

// localUTC makes the local zone UTC, so local midnight is a fixed time.
func localUTC(t *testing.T) {
	t.Helper()
	previous := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = previous })
}

func markMaintainedToday(t *testing.T, s *Store) {
	t.Helper()
	if err := atomicReplace(s.dataPath("state.json"), []byte(`{"last_success_local_date":"2026-08-19"}`+"\n")); err != nil {
		t.Fatal(err)
	}
}

// whileJobRuns runs check while job holds its running lock.
func whileJobRuns(t *testing.T, s *Store, job string, check func()) {
	t.Helper()
	if err := withFileLock(s.runningLockPath(job), false, func() error { check(); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestRunSchedule(t *testing.T) {
	localUTC(t)
	polishing := config.PreferencesMaintenance{Host: "claude", Polish: polishOn}
	cases := []struct {
		name        string
		maintenance config.PreferencesMaintenance
		pending     bool
		doneToday   bool
		polish      *autoPolishRun
		running     string
		want        runSchedule
	}{
		{
			name: "no host", pending: true,
			want: runSchedule{Pending: 1, Maintenance: jobTiming{State: timingOff, Next: "off"}, Polish: jobTiming{State: timingOff, Next: "off"}},
		},
		{
			name: "nothing waits", maintenance: claudeMaintenance,
			want: runSchedule{Maintenance: jobTiming{State: timingIdle, Next: "idle"}, Polish: jobTiming{State: timingOff, Next: "off"}},
		},
		{
			name: "due", maintenance: claudeMaintenance, pending: true,
			want: runSchedule{Pending: 1, Maintenance: jobTiming{State: timingDue, Next: "due now"}, Polish: jobTiming{State: timingOff, Next: "off"}},
		},
		{
			name: "done today", maintenance: claudeMaintenance, pending: true, doneToday: true,
			want: runSchedule{Pending: 1, Maintenance: jobTiming{State: timingScheduled, Next: "in 12h", At: "2026-08-20T00:00:00Z"}, Polish: jobTiming{State: timingOff, Next: "off"}},
		},
		{
			name: "maintenance running", maintenance: claudeMaintenance, pending: true, running: JobMaintenance,
			want: runSchedule{Pending: 1, Maintenance: jobTiming{State: timingRunning, Next: "running"}, Polish: jobTiming{State: timingOff, Next: "off"}},
		},
		{
			name: "polish never run", maintenance: polishing,
			want: runSchedule{Maintenance: jobTiming{State: timingIdle, Next: "idle"}, Polish: jobTiming{State: timingDue, Next: "due now"}},
		},
		{
			name: "polish scheduled after a failure", maintenance: polishing,
			polish: &autoPolishRun{LastPolishAt: "2026-08-19T11:00:00Z", NextPolishAt: "2026-08-21T12:00:00Z", Outcome: "failed", ErrorClass: "auth_failed"},
			want:   runSchedule{Maintenance: jobTiming{State: timingIdle, Next: "idle"}, Polish: jobTiming{State: timingScheduled, Next: "in 2d", At: "2026-08-21T12:00:00Z", Failed: "auth_failed"}},
		},
		{
			name: "polish running", maintenance: polishing, running: JobPolish,
			want: runSchedule{Maintenance: jobTiming{State: timingIdle, Next: "idle"}, Polish: jobTiming{State: timingRunning, Next: "running"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			if tc.pending {
				s = storeWithPending(t)
			}
			if tc.doneToday {
				markMaintainedToday(t, s)
			}
			if tc.polish != nil {
				if err := s.saveAutoPolish(*tc.polish); err != nil {
					t.Fatal(err)
				}
			}
			got := runSchedule{}
			read := func() { got = s.runSchedule(mustCurrent(t, s), tc.maintenance) }
			if tc.running != "" {
				whileJobRuns(t, s, tc.running, read)
			} else {
				read()
			}
			if got != tc.want {
				t.Errorf("schedule\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestHealthLineSaysWhenMaintenanceRuns(t *testing.T) {
	localUTC(t)
	cases := []struct {
		name        string
		maintenance config.PreferencesMaintenance
		doneToday   bool
		want        string
	}{
		{"due", claudeMaintenance, false, "Hunkyard preferences: 1 observations pending; maintenance due now."},
		{"done today", claudeMaintenance, true, "Hunkyard preferences: 1 observations pending; maintenance in 12h."},
		{"no host", config.PreferencesMaintenance{}, false, "Hunkyard preferences: 1 observations pending; maintenance off."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := storeWithPending(t)
			if tc.doneToday {
				markMaintainedToday(t, s)
			}
			if line, _, _ := strings.Cut(s.healthLine(mustCurrent(t, s), tc.maintenance), "\n"); line != tc.want {
				t.Errorf("health line %q, want %q", line, tc.want)
			}
		})
	}
}

func TestMaintainBackground(t *testing.T) {
	cases := []struct {
		name    string
		config  string
		args    []string
		running string
		want    map[string]any
		flag    string
	}{
		{"maintenance", `{"preferences_maintenance":{"host":"claude"}}`, nil, "", map[string]any{"status": RunStarted, "job": JobMaintenance}, "--force"},
		{"polish", `{"preferences_maintenance":{"host":"claude"}}`, []string{"--polish-now"}, "", map[string]any{"status": RunStarted, "job": JobPolish}, "--polish-now"},
		{"no host", `{}`, nil, "", map[string]any{"status": RunDisabled, "job": JobMaintenance, "reason": "no_maintenance_host"}, ""},
		{"running", `{"preferences_maintenance":{"host":"claude"}}`, []string{"--polish-now"}, JobMaintenance, map[string]any{"status": RunAlreadyRunning, "job": JobPolish}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			writeGlobalConfig(t, tc.config)
			var started []string
			previous := startDetached
			startDetached = func(argv []string, logPath string) error { started = argv; return nil }
			t.Cleanup(func() { startDetached = previous })
			var out bytes.Buffer
			run := func() {
				args := slices.Concat([]string{"maintain", "--auto", "--background", "--json", "--root", s.config.Root}, tc.args)
				if exit := Run(args, strings.NewReader(""), &out, &bytes.Buffer{}); exit != 0 {
					t.Fatalf("exit %d: %s", exit, out.String())
				}
			}
			if tc.running != "" {
				whileJobRuns(t, s, tc.running, run)
			} else {
				run()
			}
			var got map[string]any
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if tc.want["status"] == RunStarted {
				if log, _ := got["log"].(string); !strings.HasSuffix(log, "auto-maintenance.log") {
					t.Errorf("log %v", got["log"])
				}
				delete(got, "log")
			}
			if !sameValue(got, tc.want) {
				t.Errorf("reply %v, want %v", got, tc.want)
			}
			if tc.flag == "" && started != nil || tc.flag != "" && !slices.Contains(started, tc.flag) {
				t.Errorf("started %v, want the flag %q", started, tc.flag)
			}
		})
	}
}

func TestMaintainBackgroundUsage(t *testing.T) {
	for _, args := range [][]string{
		{"maintain", "--background", "--json"},
		{"maintain", "--auto", "--background", "--polish-all", "--json"},
		{"maintain", "--auto", "--background", "--due", "--json"},
	} {
		if exit := Run(args, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); exit == 0 {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestStatuslineParts(t *testing.T) {
	cases := []struct {
		name                string
		schedule            runSchedule
		maintenance, polish string
	}{
		{"nothing waits", runSchedule{Maintenance: jobTiming{State: timingIdle, Next: "idle"}, Polish: jobTiming{State: timingOff, Next: "off"}}, "ok", ""},
		{"no host and nothing pending", runSchedule{Maintenance: jobTiming{State: timingOff, Next: "off"}, Polish: jobTiming{State: timingOff, Next: "off"}}, "ok", ""},
		{"no host with observations", runSchedule{Pending: 2, Maintenance: jobTiming{State: timingOff, Next: "off"}, Polish: jobTiming{State: timingOff, Next: "off"}}, "off", ""},
		{"done today", runSchedule{Pending: 2, Maintenance: jobTiming{State: timingScheduled, Next: "in 9h"}, Polish: jobTiming{State: timingDue, Next: "due now"}}, "in 9h", " · polish due now"},
		{"failures", runSchedule{Pending: 2, Maintenance: jobTiming{State: timingDue, Next: "due now", Failed: "timeout"}, Polish: jobTiming{State: timingScheduled, Next: "in 3h", Failed: "no_adviser"}}, "failed", " · polish failed"},
		{"polish running", runSchedule{Maintenance: jobTiming{State: timingIdle, Next: "idle"}, Polish: jobTiming{State: timingRunning, Next: "running"}}, "ok", " · polish running"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if maintenance, polish := tc.schedule.statuslineParts(); maintenance != tc.maintenance || polish != tc.polish {
				t.Errorf("parts %q %q, want %q %q", maintenance, polish, tc.maintenance, tc.polish)
			}
		})
	}
}
