package preferences

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// announcement is how the terminal says that Hunkyard just did one kind of
// thing. Its lines name Hunkyard and never what it handled: no pack, skill,
// rule, path or prompt text. "{rules}" stands for the number of rules.
type announcement struct {
	emoji string
	lines []string
}

// Hosts print a line under their own hook label ("UserPromptSubmit says:
// …"), so each one names Hunkyard as the one doing the work.
var (
	rulesLoaded     = announcement{"🧲", []string{"Hunkyard salvaged {rules}.", "Hunkyard brought {rules} aboard.", "Hunkyard pulled {rules} out of mothballs.", "Hunkyard picked {rules}, fresh from the yard."}}
	rulesRestored   = announcement{"♻️", []string{"Hunkyard put {rules} back after the compaction.", "Hunkyard hauled {rules} back into context."}}
	rulesRead       = announcement{"📖", []string{"Hunkyard opened the rulebook.", "Hunkyard handed over the house rules."}}
	correctionNoted = announcement{"📌", []string{"Hunkyard stashed that correction.", "Hunkyard gave that nit a home.", "Hunkyard took the hunk hint.", "Hunkyard kept that scrap of wisdom."}}
	ruleSaved       = announcement{"💾", []string{"Hunkyard made that a yard rule.", "Hunkyard saved that rule for next time."}}
	commandBlocked  = announcement{"🛑", []string{"Hunkyard shut the gate on that command.", "Hunkyard stopped that command."}}
	checksFailed    = announcement{"🔍", []string{"Hunkyard found junk in this diff.", "Hunkyard sent this turn back for a tidy."}}
	reviewDelivered = announcement{"💬", []string{"Hunkyard brought your review back.", "Hunkyard delivered your comments."}}
	reviewSorted    = announcement{"🧺", []string{"Hunkyard sorted your review comments.", "Hunkyard went through your comments for lessons."}}
	reviewHandled   = announcement{"✅", []string{"Hunkyard ticked off that review batch.", "Hunkyard closed out that batch of feedback."}}
)

// announcedCommands are the Hunkyard commands an agent runs that are worth a
// line, the first match winning. The output has to show what the command did:
// its exit status is not enough inside a longer script, and a capture also
// succeeds when it saves nothing.
var announcedCommands = []struct {
	words        []string
	output       *regexp.Regexp
	announcement announcement
}{
	{[]string{"preferences", "capture"}, regexp.MustCompile(`\baction"?[:=]"activated"`), ruleSaved},
	{[]string{"preferences", "capture"}, regexp.MustCompile(`\baction"?[:=]"created"`), correctionNoted},
	{[]string{"feedback", "ack"}, regexp.MustCompile(`"status":"acknowledged"`), reviewHandled},
	{[]string{"feedback", "learn"}, regexp.MustCompile(`"status":"classified"`), reviewSorted},
	{[]string{"preferences", "pack", "show"}, regexp.MustCompile(`(?:\n|\\n)- `), rulesRead},
}

// announcementLasts is how long the status line shows the last announcement.
const announcementLasts = 10 * time.Second

type recentAnnouncement struct {
	At   string `json:"at"`
	Text string `json:"text"`
}

// announce returns a line of a for the host to print, and leaves it for the
// status line to show briefly.
func (s *Store) announce(a announcement, ruleCount int, seed string) string {
	rules := fmt.Sprintf("%d preferences", ruleCount)
	if ruleCount == 1 {
		rules = "1 preference"
	}
	text := a.emoji + " " + strings.ReplaceAll(pickMessage(a.lines, seed), "{rules}", rules)
	if data, err := json.Marshal(recentAnnouncement{At: s.config.Clock().UTC().Format(time.RFC3339), Text: text}); err == nil {
		_ = atomicReplace(s.dataPath("announcement.json"), data)
	}
	return text
}

// currentAnnouncement is the last announcement while it is still fresh.
func (s *Store) currentAnnouncement() string {
	data, err := os.ReadFile(s.dataPath("announcement.json"))
	if err != nil {
		return ""
	}
	var last recentAnnouncement
	if json.Unmarshal(data, &last) != nil {
		return ""
	}
	at, err := time.Parse(time.RFC3339, last.At)
	if age := s.config.Clock().Sub(at); err != nil || age < 0 || age > announcementLasts {
		return ""
	}
	return last.Text
}

// announceCommand is the line for a Hunkyard command the agent ran, or "".
func (s *Store) announceCommand(event string, payload map[string]any) string {
	tool := textField(payload["tool_name"])
	command := shellCommandText(record(payload["tool_input"])["command"])
	if !shellTools[tool] || !strings.Contains(command, "hunkyard") || toolOutcome(s.hostKind, event, tool, payload) != "succeeded" {
		return ""
	}
	// Codex sends the output as text, Claude Code as a record.
	output := textField(payload["tool_response"]) + textField(record(payload["tool_response"])["stdout"])
	ran := readShellCommands(command)
	for _, announced := range announcedCommands {
		if announced.output.MatchString(output) && slices.ContainsFunc(ran, func(run shellCommand) bool {
			return len(run.words) > len(announced.words) && filepath.Base(run.words[0]) == "hunkyard" && slices.Equal(run.words[1:len(announced.words)+1], announced.words)
		}) {
			return s.announce(announced.announcement, 0, textField(payload["session_id"])+textField(payload["tool_use_id"]))
		}
	}
	return ""
}
