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
// thing: a line in Codex, a change of the status line in Claude Code.
// The lines name Hunkyard and never what it handled: no pack, skill, rule,
// path or prompt text. "{rules}" stands for the number of rules.
type announcement struct {
	emoji  string
	motion string
	lines  []string
}

// How Claude Code's status line shows an announcement. The hunkyard-statusline
// mod animates it; without the mod it is one frame, see statuslineFrame.
const (
	motionSweep = "sweep" // light crosses the line
	motionTick  = "tick"  // the pending number goes up by one
	motionFlash = "flash" // the line flashes red
)

// Codex prints a line under its own hook label ("UserPromptSubmit says: …"),
// so each one names Hunkyard as the one doing the work.
var (
	rulesLoaded     = announcement{"🧲", motionSweep, []string{"Hunkyard salvaged {rules}.", "Hunkyard brought {rules} aboard.", "Hunkyard pulled {rules} out of mothballs.", "Hunkyard picked {rules}, fresh from the yard."}}
	rulesRestored   = announcement{"♻️", motionSweep, []string{"Hunkyard put {rules} back after the compaction.", "Hunkyard hauled {rules} back into context."}}
	rulesRead       = announcement{"📖", motionSweep, []string{"Hunkyard opened the rulebook.", "Hunkyard handed over the house rules."}}
	correctionNoted = announcement{"📌", motionTick, []string{"Hunkyard stashed that correction.", "Hunkyard gave that nit a home.", "Hunkyard took the hunk hint.", "Hunkyard kept that scrap of wisdom."}}
	ruleSaved       = announcement{"💾", motionSweep, []string{"Hunkyard made that a yard rule.", "Hunkyard saved that rule for next time."}}
	commandBlocked  = announcement{"🛑", motionFlash, []string{"Hunkyard shut the gate on that command.", "Hunkyard stopped that command."}}
	checksFailed    = announcement{"🔍", motionFlash, []string{"Hunkyard found junk in this diff.", "Hunkyard sent this turn back for a tidy."}}
	reviewDelivered = announcement{"💬", motionSweep, []string{"Hunkyard brought your review back.", "Hunkyard delivered your comments."}}
	reviewSorted    = announcement{"🧺", motionSweep, []string{"Hunkyard sorted your review comments.", "Hunkyard went through your comments for lessons."}}
	reviewHandled   = announcement{"✅", motionSweep, []string{"Hunkyard ticked off that review batch.", "Hunkyard closed out that batch of feedback."}}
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

// statuslineSignal tells the status line of one Claude Code session what to
// show. The hunkyard-statusline mod and `preferences statusline` read it.
type statuslineSignal struct {
	At     int64  `json:"at"` // Unix milliseconds
	Motion string `json:"motion"`
}

// signalKept is how long a session's last signal stays on disk.
const signalKept = 24 * time.Hour

var plainSessionID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// StatuslineDir holds one signal file per Claude Code session.
func (s *Store) StatuslineDir() string { return s.dataPath("statusline") }

// announce shows a: Claude Code's status line plays it, and any other host
// prints a line. A later announcement in the same response replaces it.
func (s *Store) announce(response map[string]any, a announcement, ruleCount int, session, seed string) {
	if s.hostKind == "claude" {
		s.signalStatusline(session, a.motion)
		return
	}
	rules := fmt.Sprintf("%d preferences", ruleCount)
	if ruleCount == 1 {
		rules = "1 preference"
	}
	response["systemMessage"] = a.emoji + " " + strings.ReplaceAll(pickMessage(a.lines, session+seed), "{rules}", rules)
}

func (s *Store) signalStatusline(session, motion string) {
	if !plainSessionID.MatchString(session) || ensureDirectory(s.StatuslineDir()) != nil {
		return
	}
	now := s.config.Clock()
	entries, _ := os.ReadDir(s.StatuslineDir())
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) > signalKept {
			_ = os.Remove(filepath.Join(s.StatuslineDir(), entry.Name()))
		}
	}
	if data, err := json.Marshal(statuslineSignal{At: now.UnixMilli(), Motion: motion}); err == nil {
		_ = atomicReplace(filepath.Join(s.StatuslineDir(), session+".json"), data)
	}
}

// statuslineRefresh is how often, in seconds, Claude Code runs the status
// command; one is its minimum.
const statuslineRefresh = 1

// statuslineFrameLasts makes one refresh, and rarely two, show a signal. The
// margin covers a refresh that comes late.
const statuslineFrameLasts = statuslineRefresh*time.Second + 100*time.Millisecond

// currentMotion is what session's status line shows now, or "".
func (s *Store) currentMotion(session string) string {
	if !plainSessionID.MatchString(session) {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(s.StatuslineDir(), session+".json"))
	var signal statuslineSignal
	if err != nil || json.Unmarshal(data, &signal) != nil {
		return ""
	}
	if age := s.config.Clock().Sub(time.UnixMilli(signal.At)); age < 0 || age > statuslineFrameLasts {
		return ""
	}
	return signal.Motion
}

// statuslineFrame is the status line, marked while motion is current.
func statuslineFrame(motion, rules, pending, schedule string) string {
	const plain = "\x1b[22;39m"
	switch motion {
	case motionSweep:
		return "\x1b[1;38;5;51m◈ Hunkyard: " + rules + " · " + pending + " · " + schedule + plain
	case motionFlash:
		return "\x1b[1;38;5;203m◈ Hunkyard: " + rules + " · " + pending + " · " + schedule + plain
	case motionTick:
		return "◆ Hunkyard: " + rules + " · \x1b[1;38;5;220m" + pending + " ▲" + plain + " · " + schedule
	}
	return "◆ Hunkyard: " + rules + " · " + pending + " · " + schedule
}

// announceCommand announces what a Hunkyard command the agent ran did.
func (s *Store) announceCommand(response map[string]any, event string, payload map[string]any) {
	tool := textField(payload["tool_name"])
	command := shellCommandText(record(payload["tool_input"])["command"])
	if !shellTools[tool] || !strings.Contains(command, "hunkyard") || toolOutcome(s.hostKind, event, tool, payload) != "succeeded" {
		return
	}
	// Codex sends the output as text, Claude Code as a record.
	output := textField(payload["tool_response"]) + textField(record(payload["tool_response"])["stdout"])
	ran := readShellCommands(command)
	for _, announced := range announcedCommands {
		if announced.output.MatchString(output) && slices.ContainsFunc(ran, func(run shellCommand) bool {
			return len(run.words) > len(announced.words) && filepath.Base(run.words[0]) == "hunkyard" && slices.Equal(run.words[1:len(announced.words)+1], announced.words)
		}) {
			s.announce(response, announced.announcement, 0, textField(payload["session_id"]), textField(payload["tool_use_id"]))
			return
		}
	}
}
