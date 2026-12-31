//go:build !windows

package reviewrequests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const othersJobs = "MAILTO=\"\"\n# BEGIN HUNKYARD PREFERENCES\n17 * * * * hunkyard preferences maintain\n# END HUNKYARD PREFERENCES\n0 9 * * 1 /usr/bin/backup"

func TestTheCronJobLeavesOthersAlone(t *testing.T) {
	folder, home := fakeCommand(t, "crontab"), t.TempDir()
	gh := fakeCommand(t, "gh")
	table := filepath.Join(folder, "table")
	if err := os.WriteFile(table, []byte(othersJobs), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := InstallCron(home, "/opt/it's 100%/hunkyard"); err != nil {
			t.Fatal(err)
		}
	}
	text, _ := os.ReadFile(table)
	if rest, isKept := strings.CutPrefix(string(text), othersJobs+"\n"); !isKept || strings.Count(rest, cronBegin) != 1 || !HasCron() {
		t.Errorf("table:\n%s", text)
	}
	for _, part := range []string{"\n*/5 * * * * PATH='" + gh, `'/opt/it'\''s 100\%/hunkyard' _review-requests >> '` + home} {
		if !strings.Contains(string(text), part) {
			t.Errorf("%q is not in\n%s", part, text)
		}
	}
	if err := RemoveCron(home); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(table); string(text) != othersJobs+"\n" || HasCron() {
		t.Errorf("after removing:\n%s", text)
	}
}

func TestADamagedCronBlockIsLeftAlone(t *testing.T) {
	folder := fakeCommand(t, "crontab")
	table := filepath.Join(folder, "table")
	backup := cronBegin + "\n0 9 * * 1 /usr/bin/backup\n"
	for _, damaged := range []string{backup, cronBegin + "\n" + backup + cronEnd + "\n"} {
		if err := os.WriteFile(table, []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		if InstallCron(t.TempDir(), "/usr/bin/hunkyard") == nil || RemoveCron(t.TempDir()) == nil {
			t.Error("no error")
		}
		if text, _ := os.ReadFile(table); string(text) != damaged {
			t.Errorf("table:\n%s", text)
		}
	}
}
