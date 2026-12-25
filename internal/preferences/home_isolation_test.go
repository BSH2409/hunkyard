package preferences

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// TestMain keeps tests away from the user's real configuration, so a
// configured maintenance host never starts a real model run during tests.
func TestMain(m *testing.M) {
	if !SupportedPlatform {
		// TestOpenRefusesUnsupportedPlatform covers this platform from Linux.
		fmt.Println("skipping preference engine tests:", ErrUnsupportedPlatform)
		os.Exit(0)
	}
	// Automatic jobs check the machine's network and sleep; tests choose both.
	networkUp = func() bool { return true }
	sleptSince = func(time.Time) bool { return false }
	// A background job started from a test would run this test binary again.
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
