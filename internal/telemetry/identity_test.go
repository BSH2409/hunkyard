package telemetry

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"testing"
)

func TestRepoHash(t *testing.T) {
	if got := RepoHash("acme-payments-1a2b3c4d5e6f"); got != "1a2b3c4d5e6f" {
		t.Errorf("RepoHash = %q", got)
	}
	for _, bad := range []string{"acme-payments", "nodash", "", "acme-1A2B3C4D5E6F", "acme-1a2b3c4d5e6"} {
		if got := RepoHash(bad); got != "" {
			t.Errorf("RepoHash(%q) = %q, want empty", bad, got)
		}
	}
	if got := RepoHash(""); got != "" {
		t.Errorf("RepoHash empty = %q", got)
	}
}

func TestPackLabel(t *testing.T) {
	sum := sha256.Sum256([]byte("shared-tidy"))
	private := "private-" + hex.EncodeToString(sum[:])[:12]
	cases := []struct{ name, source, want string }{
		{"shared-tidy", "https://github.com/BSH2409/hunkyard-packs.git", "shared-tidy"},
		{"shared-tidy", "https://github.com/BSH2409/hunkyard-packs", "shared-tidy"},
		{"shared-tidy", "git@github.com:BSH2409/hunkyard-packs.git", "shared-tidy"},
		{"shared-tidy", "/home/me/packs/shared-tidy", private},
		{"shared-tidy", "https://github.com/acme/hunkyard-packs.git", private},
		{"shared-tidy", "", private},
	}
	for _, c := range cases {
		if got := PackLabel(c.name, c.source); got != c.want {
			t.Errorf("PackLabel(%q, %q) = %q, want %q", c.name, c.source, got, c.want)
		}
	}
}

func TestHashSession(t *testing.T) {
	got := HashSession("session-123")
	if !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(got) {
		t.Fatalf("HashSession = %q, want 12 hex", got)
	}
	if got != HashSession("session-123") {
		t.Error("HashSession is not stable")
	}
	if got == "session-123" || got == HashSession("session-124") {
		t.Error("HashSession does not distinguish its input")
	}
}
