package reviewrequests

import (
	"fmt"
	"strings"

	"github.com/BSH2409/hunkyard/internal/discussion"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

var (
	partlyReviewed         = webhook.Status{Label: "Partly reviewed", Color: "#b06000", Icon: "rate_review"}
	readyToApprove         = webhook.Status{Label: "Ready to approve", Color: "#188038", Icon: "check_circle"}
	lookFirst              = webhook.Status{Label: "Look before you approve", Color: "#b06000", Icon: "rate_review"}
	changesRequested       = webhook.Status{Label: "Changes requested", Color: "#b06000", Icon: "rate_review"}
	trial                  = webhook.Status{Label: "Trial, nothing posted", Color: "#1a73e8", Icon: "science"}
	outdated               = webhook.Status{Label: "New commits since my review", Color: "#5f6368", Icon: "history"}
	reviewFailed           = webhook.Status{Label: "Review failed", Color: "#c5221f", Icon: "error"}
	nothingChanged         = webhook.Status{Label: "Asked again, nothing changed", Color: "#5f6368", Icon: "history"}
	statusWaitsForTomorrow = webhook.Status{Label: "Waiting until tomorrow", Color: "#5f6368", Icon: "schedule"}
	onHold                 = webhook.Status{Label: "Review on hold", Color: "#5f6368", Icon: "pause_circle"}
	signInAgain            = webhook.Status{Label: "Sign in again", Color: "#c5221f", Icon: "error"}
	statusUsageLimit       = webhook.Status{Label: "Usage limit reached", Color: "#5f6368", Icon: "schedule"}
)

const (
	listedFindings = 5
	listedLength   = 200
)

func (r *Record) message(status webhook.Status, sections ...webhook.Section) webhook.Message {
	return webhook.Message{
		Status:   status,
		Title:    fmt.Sprintf("#%d %s", r.Number, r.Title),
		Link:     r.URL,
		Project:  r.Repository,
		Thread:   fmt.Sprintf("hunkyard-review-%s-%d", strings.ReplaceAll(r.Repository, "/", "-"), r.Number),
		Sections: sections,
	}
}

// tell leaves a message for the worker to send.
func (r *Record) tell(status webhook.Status, sections ...webhook.Section) {
	r.Unsent = append(r.Unsent, r.message(status, sections...))
}

// resultMessage tells how a finished review of the commit head went.
func (r *Record) resultMessage(status webhook.Status, asked Request, head string, findings []Finding, pull pullRequest, notes []string) webhook.Message {
	var blocking, optional, unconfirmed []Finding
	for _, finding := range findings {
		switch {
		case finding.isBlocking():
			blocking = append(blocking, finding)
		case finding.Kind == suggestion || finding.IsConfirmed:
			optional = append(optional, finding)
		default:
			unconfirmed = append(unconfirmed, finding)
		}
	}
	review := webhook.Section{Heading: "Review", Text: "Nothing stops a deployment. Approve it on GitHub if you agree."}
	if status == partlyReviewed {
		review.Text = "Nothing in what I read stops a deployment."
	}
	if status == lookFirst {
		review.Text = "I found something that could go wrong, but could not confirm it. Look at it before you approve."
	}
	if pull.Head != head {
		notes = append([]string{fmt.Sprintf("This is about commit %.7s. There are newer commits, which I have not reviewed.", head)}, notes...)
		if status == readyToApprove || status == lookFirst {
			status, review.Text = outdated, "Nothing in the commit I reviewed stops a deployment. Look at the newer ones before you approve."
		}
	}
	if len(blocking) > 0 {
		review = webhook.Section{Heading: "Stops a deployment", Text: findingList(blocking)}
	}
	sections := []webhook.Section{review}
	if len(optional) > 0 {
		sections = append(sections, webhook.Section{Heading: "Optional", Text: findingList(optional)})
	}
	if len(unconfirmed) > 0 {
		sections = append(sections, webhook.Section{Heading: "Could not confirm", Text: findingList(unconfirmed)})
	}
	if len(pull.FailingChecks) > 0 {
		sections = append(sections, webhook.Section{Heading: "Failing checks", Text: harmless(strings.Join(pull.FailingChecks, ", "), listedLength)})
	}
	for _, note := range notes {
		sections = append(sections, webhook.Section{Heading: "Note", Text: note})
	}
	return r.message(status, append(sections, askedBy(asked))...)
}

func askedBy(asked Request) webhook.Section {
	by := fmt.Sprintf("@%s, for @%s", asked.By, asked.Account)
	if asked.isOwn() {
		by = "You, as @" + asked.Account
	}
	return webhook.Section{Heading: "Asked by", Text: by}
}

func findingList(findings []Finding) string {
	var lines []string
	for _, finding := range findings[:min(len(findings), listedFindings)] {
		title := finding.Title
		if finding.Kind == guidanceConflict {
			title = fmt.Sprintf("%s suggests %q. More reasonable: %s", finding.Source, finding.Rule, finding.Suggestion)
		}
		line := fmt.Sprintf("- %s: %s", finding.place(), harmless(discussion.Redact(oneLine(title)), listedLength))
		if finding.isRaised() {
			line += " (already in a comment)"
		}
		lines = append(lines, line)
	}
	if more := len(findings) - listedFindings; more > 0 {
		lines = append(lines, fmt.Sprintf("- and %d more", more))
	}
	return strings.Join(lines, "\n")
}

func fileList(files []string) string {
	var names []string
	for _, file := range files[:min(len(files), listedFindings)] {
		names = append(names, "`"+strings.ReplaceAll(file, "`", "")+"`")
	}
	text := strings.Join(names, ", ")
	if more := len(files) - len(names); more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}

func (f Finding) place() string {
	name := strings.ReplaceAll(f.Path[strings.LastIndex(f.Path, "/")+1:], "`", "")
	if f.Line == 0 {
		return "`" + name + "`"
	}
	return fmt.Sprintf("`%s:%d`", name, f.Line)
}
