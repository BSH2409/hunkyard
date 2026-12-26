package preferences

import (
	"regexp"
	"strings"
)

// conventionLanguage matches a stated convention that analyzeSignals does
// not capture: "we don't use X here", "use X, not Y", "our services do X".
var conventionLanguage = regexp.MustCompile(`(?i)\b(?:we|our (?:team|code|codebase|repo|services|tests))\s+(?:(?:should|don'?t|do not|never|always|only|usually|rather)\s+){0,2}(?:use|prefer|avoid|follow|keep|name|put|write|call|supply)\b|\b(?:use|write|call|name)\s+\S+(?:\s+\S+){0,4}?,?\s+(?:not|instead of|rather than)\s+\S|\b(?:our|the|a) convention\b`)

// longestCuedPrompt is the length over which a prompt is a brief or a pasted
// text, where a stray "never" says little about a correction.
const longestCuedPrompt = 1200

const correctionCueOpening = "This message may state a coding convention."

// correctionCue reminds the agent, at the moment the user corrects it, how
// to keep the correction. It asks the agent to judge, because the wording
// alone cannot tell a lasting rule from a one-off request.
func (s *Store) correctionCue(authored string, payload map[string]any) string {
	if authored == "" || len(authored) > longestCuedPrompt || strings.HasSuffix(authored, "?") {
		return ""
	}
	if _, _, corrects := analyzeSignals(authored); !corrects && !conventionLanguage.MatchString(authored) {
		return ""
	}
	if !sanitize(authored).Accepted || s.isScriptedPrompt(payload) {
		return ""
	}
	return correctionCueOpening + " If it applies beyond this task, save it after making the change, with the user's own words on stdin: " +
		"`hunkyard preferences capture --explicit --directive 'ONE IMPERATIVE SENTENCE' --scope repository|global --surface SURFACE --json` " +
		"(surfaces: " + strings.Join(surfaces, ", ") + "). If it is only about this task, save nothing."
}
