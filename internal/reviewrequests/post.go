package reviewrequests

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/discussion"
)

const (
	postedPartLimit = 1000
	postedRuleLimit = 400
	// GitHub refuses a text of more than 65,536 characters.
	bodyLimit = 60_000
)

var (
	codeSpan       = regexp.MustCompile("(?s)```.*?```|`[^`\n]+`")
	imagePattern   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	linkPattern    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	webAddress     = regexp.MustCompile(`(?i)\b(?:https?://|www\.)\S+`)
	mentionPattern = regexp.MustCompile(`@[A-Za-z0-9][A-Za-z0-9/_-]*`)
)

type reviewComment struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side"`
	Body string `json:"body"`
}

// requestChanges is the only thing that is ever written to GitHub. It returns the
// text it posted, or nothing when no finding stops the deployment, and how many
// findings it kept back because they seem to have a credential in them.
func (a account) requestChanges(ctx context.Context, repository string, number int, pull pullRequest, copied checkout, findings []Finding, mark string) (string, int, error) {
	withheld := 0
	findings = slices.DeleteFunc(slices.Clone(findings), func(finding Finding) bool {
		if !finding.isBlocking() && (finding.Kind != guidanceConflict || !finding.IsConfirmed || finding.isRaised()) {
			return true
		}
		text := strings.Join([]string{finding.Title, finding.Explanation, finding.Suggestion, finding.Rule}, "\n")
		if discussion.Redact(text) != text {
			withheld++
			return true
		}
		return false
	})
	if !slices.ContainsFunc(findings, Finding.isBlocking) {
		return "", withheld, nil
	}
	rank := map[bool]int{true: 0, false: 1}
	slices.SortStableFunc(findings, func(a, b Finding) int {
		return cmp.Compare(rank[a.isBlocking()], rank[b.isBlocking()])
	})
	address, err := repositoryAddress(repository)
	if err != nil {
		return "", withheld, err
	}
	address = fmt.Sprintf("%s/pulls/%d/reviews", address, number)
	text, err := a.post(ctx, address, pull.Head, mark, findings, copied.shown)
	if err != nil && strings.Contains(err.Error(), "HTTP 422") {
		// GitHub refuses the whole review for one line that its own diff leaves out.
		text, err = a.post(ctx, address, pull.Head, mark, findings, nil)
	}
	return text, withheld, err
}

func reviewMark(mark string) string { return "<!-- review " + mark + " -->" }

// post puts a finding on its line when the diff shows it, and otherwise in the text
// of the review. One that a comment already explains only gets a line there.
func (a account) post(ctx context.Context, address, head, mark string, findings []Finding, shown map[string]map[int]bool) (string, error) {
	var body, posted strings.Builder
	body.WriteString("This should not be deployed yet.\n")
	comments := []reviewComment{}
	leftOut := 0
	if slices.ContainsFunc(findings, Finding.isRaised) {
		body.WriteString("\nStill open from earlier comments:\n\n")
	}
	for _, finding := range findings {
		if finding.isRaised() {
			fmt.Fprintf(&body, "- %s: %s ([comment](%s))\n", finding.place(), harmless(strings.Join(strings.Fields(finding.Title), " "), postedRuleLimit), finding.RaisedIn)
		}
	}
	for _, finding := range findings {
		if finding.isRaised() {
			continue
		}
		if shown[finding.Path][finding.Line] {
			comments = append(comments, reviewComment{finding.Path, finding.Line, "RIGHT", finding.comment()})
		} else {
			place := strings.ReplaceAll(finding.Path, "`", "")
			if finding.Line > 0 {
				place = fmt.Sprintf("%s:%d", place, finding.Line)
			}
			entry := fmt.Sprintf("\n`%s`: %s\n", place, finding.comment())
			if body.Len()+len(entry) > bodyLimit {
				leftOut++
				continue
			}
			body.WriteString(entry)
		}
	}
	if leftOut > 0 {
		fmt.Fprintf(&body, "\n%d more findings are not listed here.\n", leftOut)
	}
	fmt.Fprintf(&body, "\nPush a fix and request my review again for another look.\n%s", reviewMark(mark))
	posted.WriteString(body.String())
	for _, comment := range comments {
		fmt.Fprintf(&posted, "\n\n%s:%d\n%s", comment.Path, comment.Line, comment.Body)
	}
	payload, err := json.Marshal(map[string]any{"commit_id": head, "event": "REQUEST_CHANGES", "body": body.String(), "comments": comments})
	if err != nil {
		return "", err
	}
	if _, err := runGH(ctx, a.token, payload, "api", "--method", "POST", address, "--input", "-"); err != nil {
		return "", err
	}
	return posted.String(), nil
}

// arrived finds the text of a review for which GitHub gave no answer.
func (a account) arrived(ctx context.Context, repository string, number int, mark string) (string, bool, error) {
	address, err := repositoryAddress(repository)
	if err != nil {
		return "", false, err
	}
	reviews, err := everyPage[remark](ctx, a, fmt.Sprintf("%s/pulls/%d/reviews?per_page=100", address, number))
	if err != nil {
		return "", false, err
	}
	at := slices.IndexFunc(reviews, func(review remark) bool {
		return strings.EqualFold(review.User.Login, a.login) && strings.Contains(review.Body, reviewMark(mark))
	})
	if at < 0 {
		return "", false, nil
	}
	return reviews[at].Body, true, nil
}

func (f Finding) comment() string {
	explanation, fix := harmless(f.Explanation, postedPartLimit), harmless(f.Suggestion, postedPartLimit)
	rule := harmless(strings.Join(strings.Fields(f.Rule), " "), postedRuleLimit)
	if f.Kind == guidanceConflict {
		return fmt.Sprintf("`%s` suggests this:\n\n> %s\n\nA more reasonable approach here: %s\n\n%s\n\nOptional: this does not hold up the pull request.", f.Source, rule, fix, explanation)
	}
	text := "**" + harmless(strings.Join(strings.Fields(f.Title), " "), postedRuleLimit) + "**\n\n" + explanation
	if fix != "" {
		text += "\n\n**Suggested fix:** " + fix
	}
	switch {
	case f.Source != "":
		text += fmt.Sprintf("\n\nThe rule, from `%s`:\n\n> %s", f.Source, rule)
	case rule != "":
		text += "\n\nThe rule:\n\n> " + rule
	}
	return text
}

// harmless keeps text that a pull request may have shaped from loading, linking or
// notifying anything. Code stays as it is, since GitHub shows it as plain text.
func harmless(text string, limit int) string {
	text = shortened(strings.TrimSpace(text), limit)
	if strings.Count(text, "```")%2 == 1 {
		text += "\n```"
	}
	plain := func(part string) string {
		part = imagePattern.ReplaceAllString(part, "$1")
		part = linkPattern.ReplaceAllString(part, "$1")
		part = webAddress.ReplaceAllString(part, "(link removed)")
		part = strings.ReplaceAll(part, "<", "&lt;")
		return mentionPattern.ReplaceAllString(part, "`$0`")
	}
	var safe strings.Builder
	at := 0
	for _, code := range codeSpan.FindAllStringIndex(text, -1) {
		safe.WriteString(plain(text[at:code[0]]))
		safe.WriteString(text[code[0]:code[1]])
		at = code[1]
	}
	safe.WriteString(plain(text[at:]))
	return safe.String()
}
