package preferences

import (
	"strings"
	"testing"
)

func TestPrivacyReferenceParity(t *testing.T) {
	var fixtures struct {
		Cases []struct {
			Name, Input     string
			Accepted        bool
			Excerpt, Reason *string
			Fingerprint     string
		}
	}
	readContract(t, "privacy.json", &fixtures)
	for _, c := range fixtures.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got := sanitize(c.Input)
			if got.Accepted != c.Accepted || got.Fingerprint != c.Fingerprint || got.Excerpt != value(c.Excerpt) || got.Reason != value(c.Reason) {
				t.Fatal("privacy result differs from reference (input withheld)")
			}
		})
	}
}

func TestPrivacyInvalidUTF8(t *testing.T) {
	got := sanitize("prefer " + string([]byte{0xff}))
	if !got.Accepted || got.Excerpt != "prefer �" {
		t.Fatal("invalid UTF-8 not normalized safely")
	}
	if got := sanitize("password=synthetic-test-value"); got.Accepted || got.Reason != "sensitive_content" || got.Excerpt != "" {
		t.Fatal("credential assignment accepted")
	}
	if got := sanitize("prefer " + strings.Repeat("é", 1200)); len([]rune(got.Excerpt)) != 1000 {
		t.Fatal("excerpt length differs")
	}
}

func value(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func TestSanitizeRemembersOnlyCleanText(t *testing.T) {
	tests := []struct {
		name, text string
		remembered bool
	}{
		{"clean", "Prefer early returns in handlers.", true},
		{"redacted", "Mail reviewer@example.com about handlers.", false},
		{"sensitive", "password = hunter2 in handlers", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := sanitize(tt.text)
			if second := sanitize(tt.text); second != first {
				t.Fatalf("second result = %+v, want %+v", second, first)
			}
			if allocations := testing.AllocsPerRun(10, func() { sanitize(tt.text) }); (allocations <= 1) != tt.remembered {
				t.Fatalf("a repeated check made %v allocations, remembered should be %v", allocations, tt.remembered)
			}
		})
	}
}
