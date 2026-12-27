package preferences

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// Go's regexp package runs in time linear in the text, so a pack cannot make
// matching slow.

const (
	signalLimit        = 6
	signalPatternRunes = 200
	signalTextLimit    = 64 << 10
	// Lifts a matched rule above every rule without signals, and sinks a rule
	// whose signals all missed; scores stay between 0 and 1.5.
	signalBoost = 2.0
)

func checkSignals(patterns []string) error {
	if len(patterns) > signalLimit {
		return fmt.Errorf("a rule has at most %d signals", signalLimit)
	}
	for _, pattern := range patterns {
		if pattern == "" || len([]rune(pattern)) > signalPatternRunes {
			return fmt.Errorf("a signal is 1 to %d characters", signalPatternRunes)
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("invalid signal %q: %w", pattern, err)
		}
	}
	return nil
}

var signalCache sync.Map

func compiledSignal(pattern string) *regexp.Regexp {
	if cached, ok := signalCache.Load(pattern); ok {
		return cached.(*regexp.Regexp)
	}
	compiled, err := regexp.Compile(pattern)
	if err != nil {
		return nil
	}
	signalCache.Store(pattern, compiled)
	return compiled
}

func signalFit(patterns []string, code string) int {
	if len(patterns) == 0 {
		return 0
	}
	if len(code) > signalTextLimit {
		code = code[:signalTextLimit]
	}
	for _, pattern := range patterns {
		if compiled := compiledSignal(pattern); compiled != nil && compiled.MatchString(code) {
			return 1
		}
	}
	return -1
}

func editCode(written, nearby string) string {
	return strings.TrimSpace(written + "\n" + nearby)
}
