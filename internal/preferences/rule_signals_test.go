package preferences

import (
	"strings"
	"testing"
)

func TestSignalFit(t *testing.T) {
	code := "class Ghost\n  def method_missing(name, *args)\n    super\n  end\nend\n"
	cases := []struct {
		name     string
		patterns []string
		want     int
	}{
		{"no signals", nil, 0},
		{"one matches", []string{`\bdefine_method\b`, `\bdef\s+method_missing\b`}, 1},
		{"none matches", []string{`\bdefine_method\b`, `(?m)^\s*rescue\s+Exception\b`}, -1},
		{"invalid pattern is skipped", []string{`(`}, -1},
	}
	for _, c := range cases {
		if got := signalFit(c.patterns, code); got != c.want {
			t.Errorf("%s: fit = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestCheckSignals(t *testing.T) {
	for _, bad := range [][]string{{`(`}, {`(?<=x)y`}, {""}, {strings.Repeat("a", signalPatternRunes+1)}, make([]string, signalLimit+1)} {
		if checkSignals(bad) == nil {
			t.Errorf("signals %q accepted", bad)
		}
	}
	if err := checkSignals([]string{`\bdef\s+\w+`, `(?m)^\s*private\s*$`}); err != nil {
		t.Fatal(err)
	}
}

func TestPackSignalsParsedAndRecorded(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "ruby", map[string]string{
		"meta": "---\nsurface: ruby\ntier: edit\nlanguages: ruby\n---\n" +
			"- [ghost-methods] When overriding `method_missing`, pass unrecognized messages to `super`.\n" +
			"  signal: \\bdef\\s+method_missing\\b\n" +
			"  signal: \\brespond_to_missing\\?\n" +
			"- [broken] A rule with a broken signal.\n" +
			"  signal: (\n" +
			"- [plain] Prefer keyword arguments for options.\n",
	})
	result, err := s.importPack(dir, packTarget{scope: "global"}, false)
	if err != nil || result.Added != 2 || result.SkippedInvalid != 1 {
		t.Fatalf("import = %+v %v", result, err)
	}
	file := s.loadPackRegistry().Packs["shared-ruby"].Files[0]
	ghost := packRuleID("shared-ruby", "ghost-methods")
	if got := file.Signals[ghost]; len(got) != 2 || got[0] != `\bdef\s+method_missing\b` {
		t.Fatalf("signals = %v", file.Signals)
	}
	if _, has := file.Signals[packRuleID("shared-ruby", "plain")]; has {
		t.Fatal("a rule without signals has signals")
	}
}

func TestEditLoadsRulesWhoseSignalsMatchFirst(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	var body strings.Builder
	body.WriteString("---\nsurface: ruby\ntier: edit\nlanguages: ruby\n---\n")
	for _, key := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		body.WriteString("- [" + key + "] Ruby rule " + key + " about something unrelated.\n  signal: \\bunrelated_" + key + "\\b\n")
	}
	body.WriteString("- [ghost] When overriding method_missing, pass unrecognized messages to super.\n  signal: \\bdef\\s+method_missing\\b\n")
	writeHeaderedPack(t, s, dir, "ruby", map[string]string{"meta": body.String()})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	response := editContext(t, s, "Write", map[string]any{"file_path": "/repo/app/models/ghost.rb", "content": "class Ghost\n  def method_missing(name)\n  end\nend\n"})
	context := textField(record(response["hookSpecificOutput"])["additionalContext"])
	first := strings.Index(context, "\n- ")
	if first < 0 || !strings.HasPrefix(context[first+3:], "When overriding method_missing") {
		t.Fatalf("the rule whose signal matched is not first:\n%s", context)
	}
}
