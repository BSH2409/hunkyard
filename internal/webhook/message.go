// Package webhook posts an agent's message to the chat webhook the user set.
package webhook

import (
	"errors"
	"fmt"
	"html"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/discussion"
)

type Kind string

const (
	Waiting Kind = "waiting"
	Done    Kind = "done"
	Failed  Kind = "failed"
)

const (
	titleLimit = 200
	bodyLimit  = 3000
)

var looks = map[Kind]struct{ label, color, icon string }{
	Waiting: {"Needs your answer", "#b06000", "help"},
	Done:    {"Finished", "#188038", "check_circle"},
	Failed:  {"Failed", "#c5221f", "error"},
}

type Section struct{ Heading, Text string }

type Message struct {
	Kind            Kind
	Title           string
	Sections        []Section
	Project, Branch string
	// Thread is the key Google Chat groups messages by.
	Thread string
}

// Parse takes the first line as the title and reads the rest as Markdown, with a
// section for each "## " heading. It redacts credentials it recognises.
func Parse(kind Kind, text string) (Message, error) {
	if _, isKnown := looks[kind]; !isKnown {
		return Message{}, fmt.Errorf("unknown kind %q: use waiting, done or failed", kind)
	}
	title, body, _ := strings.Cut(strings.TrimSpace(discussion.Redact(text)), "\n")
	title = strings.TrimSpace(strings.TrimLeft(title, "#"))
	if title == "" {
		return Message{}, errors.New("the message is empty: write it on standard input, the title on the first line")
	}
	return Message{Kind: kind, Title: shortened(title, titleLimit), Sections: sectionsOf(shortened(strings.TrimSpace(body), bodyLimit))}, nil
}

func shortened(text string, limit int) string {
	characters := []rune(text)
	if len(characters) <= limit {
		return text
	}
	return string(characters[:limit-1]) + "…"
}

func sectionsOf(body string) []Section {
	var sections []Section
	var current Section
	finish := func() {
		if current.Text = strings.TrimSpace(current.Text); current.Text != "" {
			sections = append(sections, current)
		}
	}
	isInCode := false
	for line := range strings.Lines(body) {
		if strings.HasPrefix(line, "```") {
			isInCode = !isInCode
		}
		if heading, isHeading := strings.CutPrefix(line, "## "); isHeading && !isInCode {
			finish()
			current = Section{Heading: strings.TrimSpace(heading)}
			continue
		}
		current.Text += line
	}
	finish()
	return sections
}

// compact puts a section of one line on its heading's line.
func (s Section) compact(bold string) string {
	switch {
	case s.Heading == "":
		return s.Text
	case strings.Contains(s.Text, "\n") || strings.HasPrefix(s.Text, "- "):
		return bold + s.Heading + bold + "\n" + s.Text
	}
	return bold + s.Heading + ":" + bold + " " + s.Text
}

func joined(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), " · ")
}

func (m Message) payloadFor(host string) map[string]any {
	look := looks[m.Kind]
	headline := look.label + ": " + m.Title
	if host != googleChat {
		var lines []string
		for _, section := range m.Sections {
			lines = append(lines, section.compact(""))
		}
		return map[string]any{"text": strings.TrimSpace(headline + "\n" + joined(m.Project, m.Branch) + "\n\n" + strings.Join(lines, "\n"))}
	}
	status := fmt.Sprintf(`<font color="%s">%s</font>`, look.color, look.label)
	// A card's own header takes only an image from the web as its icon.
	widgets := []any{map[string]any{"decoratedText": map[string]any{
		"startIcon": map[string]any{"materialIcon": map[string]any{"name": look.icon}},
		"text":      "<b>" + html.EscapeString(m.Title) + "</b><br>" + joined(status, html.EscapeString(m.Project), html.EscapeString(m.Branch)),
		"wrapText":  true,
	}}}
	for _, section := range m.Sections {
		widgets = append(widgets, map[string]any{"textParagraph": map[string]any{"text": section.compact("**"), "textSyntax": "MARKDOWN"}})
	}
	// Google Chat draws a divider and a margin around every section of a card.
	card := map[string]any{"sections": []any{map[string]any{"widgets": widgets}}}
	// A phone's notification shows the fallback text.
	payload := map[string]any{"fallbackText": headline, "cardsV2": []any{map[string]any{"cardId": "hunkyard", "card": card}}}
	if m.Thread != "" {
		payload["thread"] = map[string]any{"threadKey": m.Thread}
	}
	return payload
}
