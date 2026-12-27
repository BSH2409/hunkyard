package preferences

import (
	"regexp"
	"unicode"
)

var (
	emphasisWord    = regexp.MustCompile(`(?i)\b(always|never|must|important|strictly)\b`)
	hedge           = regexp.MustCompile(`(?i)\b(try to|where possible|if possible|when possible|consider)\b`)
	bareProhibition = regexp.MustCompile(`(?i)^(do not|don't|avoid)\b`)
	namesAnOutcome  = regexp.MustCompile(`(?i)\b(instead|unless|use|keep|prefer)\b|[;:]`)
	secondSentence  = regexp.MustCompile(`[.!?] +\p{Lu}`)
)

func ruleWritingProblems(directive string) []string {
	problems := []string{}
	if first := []rune(directive); len(first) > 0 && !unicode.IsUpper(first[0]) {
		problems = append(problems, "start with a capitalized verb or condition")
	}
	if secondSentence.MatchString(directive) {
		problems = append(problems, "one sentence, one behaviour: split into two rules")
	}
	if word := emphasisWord.FindString(directive); word != "" {
		problems = append(problems, "plain weight: drop \""+word+"\"")
	}
	if phrase := hedge.FindString(directive); phrase != "" {
		problems = append(problems, "no hedge: drop \""+phrase+"\" or name the exception")
	}
	if bareProhibition.MatchString(directive) && !namesAnOutcome.MatchString(bareProhibition.ReplaceAllString(directive, "")) {
		problems = append(problems, "say what to do: name the replacement")
	}
	return problems
}
