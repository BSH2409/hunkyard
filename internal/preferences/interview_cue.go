package preferences

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/BSH2409/hunkyard/internal/tools"
)

// interviewWords are the ways to ask for an interview. Words that ask for criticism, a
// test or a list, such as "poke holes in it", "quiz me" and "brainstorm names", mean
// something else.
const interviewWords = `(?:(?:grill|interview|interrogate|question|cross[- ]?examine) me|pick my brain|dev-il['’]?s advocate|` +
	`ask me (?:[\w'’-]+ ){0,4}questions?|ask (?:me )?(?:[\w'’-]+ ){0,2}clarifying questions?|ask (?:[\w'’-]+ ){0,3}questions? (?:first|before you)|` +
	`let(?:['’]?s| us) (?:first )?(?:brainstorm|discuss)|let(?:['’]?s| us) (?:first )?(?:talk|think|hash|work) (?:[\w'’-]+ ){0,3}(?:through|over|out)|` +
	`(?:brainstorm|discuss|talk|think) (?:[\w'’-]+ ){0,4}with me|(?:brainstorm|discuss) (?:[\w'’-]+ ){0,4}(?:first|before (?:you|we)))\b`

var (
	// interviewRequest is something to do, not something talked about.
	interviewRequest  = regexp.MustCompile(`(?i)(?:^|[.!?,;:\n]\s*|\b(?:please|then|and|but|first|you to|want to|like to|can you|could you|will you|just|now)\s+)` + interviewWords)
	declinesInterview = regexp.MustCompile(`(?i)\b(?:no need|don'?t|do not|not|never|without|stop)\b[^.!?\n]{0,20}\b` + interviewWords +
		`|\bbrainstorm (?:[\w'’-]+ ){0,3}(?:names?|titles?)\b|\bdiscuss why\b`)
	changeRequest = regexp.MustCompile(`(?i)\b(?:add|build|change|convert|create|design|develop|extend|implement|improve|integrate|introduce|make|migrate|move|redesign|refactor|remove|rename|replace|rework|rewrite|split|support|write)\b`)
	// questionOrReviewOpening opens a prompt that an interview would only delay.
	questionOrReviewOpening = regexp.MustCompile(`(?i)^(?:(?:please|can you|could you|will you|would you)\s+)*(?:why|what|how|when|where|who|which|is|are|does|did|was|were|should|explain|tell me|review|check|look|investigate|debug|fix)\b`)
	refusesQuestions        = regexp.MustCompile(`(?i)\b(?:no|without|don'?t ask|do not ask)\b[^.\n]{0,20}\bquestions?\b`)
	endsInterview           = regexp.MustCompile(`(?i)^(?:(?:ok|okay|yes|great)[,.]?\s+)?(?:(?:go ahead|proceed|stop asking|(?:just )?(?:build|do) it)\b|(?:go|start|stop|enough|that'?s enough)\s*(?:$|[.,!;:\n]))`)
)

// interviewCue also notes in state whether an interview is open, which the caller
// saves.
func (s *Store) interviewCue(authored string, payload map[string]any, state *sessionState) string {
	home, _ := os.UserHomeDir()
	switches, err := tools.Read(tools.File(home))
	isAsked := interviewRequest.MatchString(authored) && !declinesInterview.MatchString(authored)
	if err != nil || !switches.IsOn(tools.Host(s.hostKind), tools.DevilsAdvocate) || !isAsked && endsInterview.MatchString(authored) {
		state.IsInterviewing = false
		return ""
	}
	words := len(strings.Fields(authored))
	isLongChange := !state.HasInterviewed && switches.IsOptionOn(tools.DevilsAdvocateLongRequests) &&
		words >= switches.Number(tools.DevilsAdvocateWords) && words <= longestRestatedWords &&
		changeRequest.MatchString(authored) && !questionOrReviewOpening.MatchString(authored) && !refusesQuestions.MatchString(authored)
	if !isAsked && !isLongChange || s.isScriptedPrompt(payload) {
		return ""
	}
	state.IsInterviewing, state.HasInterviewed = true, true
	return interviewText(switches.Number(tools.DevilsAdvocateQuestions))
}

func interviewText(questions int) string {
	pace := "one per message"
	if questions > 1 {
		pace = fmt.Sprintf("up to %d per message, numbered", questions)
	}
	return "The user wants to be interviewed before you change anything. First read the code, docs and history, and settle every fact they hold yourself. " +
		"Then ask in plain text for the decisions only the user can make, " + pace + ", starting with what changes the most: say what depends on it, recommend an answer, end your turn and wait. " +
		"With the first question, say that \"go\" skips the rest. Choose the next question from the reply. " +
		"Where a default is easy to change later, take it and note it instead of asking. If the user asks something back, answer, then return to your question. Edit nothing meanwhile. " +
		"Stop when no open decision would change the work, or when the user says go. Then list the decisions and the defaults you took. Start work if the user said go; otherwise ask whether to start."
}

func (s *Store) endInterview(session string) {
	if s.loadSession(session).IsInterviewing {
		_ = s.updateSession(session, func(stored *sessionState) { stored.IsInterviewing = false })
	}
}
