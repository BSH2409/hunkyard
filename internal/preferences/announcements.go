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

	"github.com/BSH2409/hunkyard/internal/shellscript"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// The lines name Hunkyard and never what it handled: no pack, skill, rule,
// path or prompt text.
type announcement struct {
	emoji  string
	motion string
	lines  []string
}

const (
	motionSweep = "sweep"
	motionTick  = "tick"
	motionFlash = "flash"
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

// The output has to show what the command did: its exit status is not enough
// inside a longer script, and a capture also succeeds when it saves nothing.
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

type statuslineSignal struct {
	At     int64  `json:"at"`
	Motion string `json:"motion"`
}

const signalKept = 24 * time.Hour

var plainSessionID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

func (s *Store) StatuslineDir() string { return s.dataPath("statusline") }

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

// One second is Claude Code's minimum.
const statuslineRefresh = 1

// The margin covers a refresh that comes late.
const statuslineFrameLasts = statuslineRefresh*time.Second + 100*time.Millisecond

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

func statuslineFrame(motion, rules, pending, schedule string) termui.Line {
	text := rules + " · " + pending + schedule
	switch motion {
	case motionSweep:
		return termui.Line{{Text: "◈ Hunkyard: " + text, Attr: "\x1b[1;38;5;51m"}}
	case motionFlash:
		return termui.Line{{Text: "◈ Hunkyard: " + text, Attr: "\x1b[1;38;5;203m"}}
	case motionTick:
		return termui.Line{{Text: "◆ Hunkyard: " + rules + " · "}, {Text: pending + " ▲", Attr: "\x1b[1;38;5;220m"}, {Text: schedule}}
	}
	return termui.Plain("◆ Hunkyard: " + text)
}

func (s *Store) announceCommand(response map[string]any, event string, payload map[string]any) {
	tool := textField(payload["tool_name"])
	command := shellscript.CommandText(record(payload["tool_input"])["command"])
	if !shellTools[tool] || !strings.Contains(command, "hunkyard") || toolOutcome(s.hostKind, event, tool, payload) != "succeeded" {
		return
	}
	// Codex sends the output as text, Claude Code as a record.
	output := textField(payload["tool_response"]) + textField(record(payload["tool_response"])["stdout"])
	ran := shellscript.Read(command)
	for _, announced := range announcedCommands {
		if announced.output.MatchString(output) && slices.ContainsFunc(ran, func(run shellscript.Command) bool {
			return len(run.Words) > len(announced.words) && filepath.Base(run.Words[0]) == "hunkyard" && slices.Equal(run.Words[1:len(announced.words)+1], announced.words)
		}) {
			s.announce(response, announced.announcement, 0, textField(payload["session_id"]), textField(payload["tool_use_id"]))
			return
		}
	}
}
