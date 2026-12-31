package preferences

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// Tests stay away from the user's real configuration, so a configured
// maintenance host never starts a real model run during tests.
func TestMain(m *testing.M) {
	if !SupportedPlatform {
		fmt.Println("skipping preference engine tests:", ErrUnsupportedPlatform)
		os.Exit(0)
	}
	IsNetworkUp = func() bool { return true }
	HasSleptSince = func(time.Time) bool { return false }
	// The detached command would be this test binary, which runs every test again.
	startDetached = func([]string, string) error { return nil }
	home, err := os.MkdirTemp("", "preferences-test-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Unsetenv("HUNKYARD_PREFERENCES_HOME")
	os.Unsetenv("HUNKYARD_PREFERENCES_DELIVERY")
	os.Unsetenv("HUNKYARD_GRADING_SAMPLE_EVERY")
	// Hook installers read these before HOME; never let a test reach the real ones.
	os.Unsetenv("CLAUDE_CONFIG_DIR")
	os.Unsetenv("CODEX_HOME")
	// Set when an agent runs the tests; a scripted one would stop hooks from capturing.
	os.Unsetenv("CLAUDE_CODE_ENTRYPOINT")
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
