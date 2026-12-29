package preferences

import (
	"path"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/shellscript"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// packShadowUnreadDiff measures stopping a push, or a new pull request, when
// the agent has been shown the diff of none of the code it carries, until it
// reads the diff or signs for going ahead without. A branch is stopped once
// in a session. The arm only records: a push counts once it has run, against
// what the context had been shown before it.
const packShadowUnreadDiff = "unread-diff"

const (
	// visibleOutputPreview is how much of an output too long for the
	// conversation Claude Code shows the agent.
	visibleOutputPreview = 2000
	diffVersionLimit     = 2000
	unreadPushRetention  = 30 * 24 * time.Hour
)

// unreadPush keeps what is needed to check a recorded stop by hand. It stays
// in the preference store; telemetry gets the counts.
type unreadPush struct {
	At       string   `json:"at"`
	Session  string   `json:"session"` // hashed
	Host     string   `json:"host"`
	Folder   string   `json:"folder"`
	Commit   string   `json:"commit"`
	Files    []string `json:"files"`
	SameCall bool     `json:"same_call"`
	ByAgent  bool     `json:"by_agent"`
}

func unreadDiffObserved() bool {
	_, shadowModes := packPromptDeliveryConfig()
	return slices.Contains(shadowModes, packShadowUnreadDiff)
}

// visibleToolOutput is the output of a shell call as far as the agent saw it.
func visibleToolOutput(payload map[string]any) string {
	response := record(payload["tool_response"])
	output := toolOutput(payload) + textField(payload["error"])
	if textField(response["persistedOutputPath"]) != "" {
		return output[:min(len(output), visibleOutputPreview)]
	}
	return output
}

// pushedChange is code that a push or a new pull request sends from folder.
type pushedChange struct {
	folder, branch, commit string
	files                  []changedFile
}

// readsAndPushes finds the working tree a command prints a diff of, and what
// its pushes and new pull requests send.
func readsAndPushes(command, cwd, output string) (diffRoot string, pushes []pushedChange) {
	place := &stepObserver{cwd: cwd}
	send := func(args []string, dir string) {
		if branch, commit := pushedCommit(args, dir); commit != "" {
			pushes = append(pushes, pushedChange{folder: dir, branch: branch, commit: commit, files: codeSentBy(commit, dir, output)})
		}
	}
	for _, run := range shellscript.Read(command) {
		if gitDir, git, isGit := shellscript.GitSubcommand(run.Words, run.Dir); isGit {
			dir, _ := place.place(gitDir)
			switch git[0] {
			case "diff", "show":
				diffRoot = workingTreeRoot(dir)
			case "push":
				if !slices.Contains(git, "--dry-run") && !slices.Contains(git, "-n") {
					send(git[1:], dir)
				}
			}
		} else if path.Base(run.Words[0]) == "gh" && len(run.Words) > 2 && run.Words[1] == "pr" && run.Words[2] == "create" {
			dir, _ := place.place(run.Dir)
			send(nil, dir)
		}
	}
	return diffRoot, pushes
}

// recordUnreadPushes notes the diffs a shell call showed and judges the
// pushes it made against those the context had been shown before.
func (s *Store) recordUnreadPushes(event string, payload map[string]any, command string) {
	session, cwd := hookContextID(payload), textField(payload["cwd"])
	if session == "" || !telemetry.Enabled() || !unreadDiffObserved() {
		return
	}
	output := visibleToolOutput(payload)
	var diffRoot string
	var pushes []pushedChange
	if forgeCommand.MatchString(command) {
		diffRoot, pushes = readsAndPushes(command, cwd, output)
	}
	if event == "PostToolUseFailure" {
		pushes = nil
	}
	shown := shownVersions(output, diffRoot)
	if len(shown) == 0 && len(pushes) == 0 {
		return
	}
	var judged []judgedPush
	if s.updateSession(session, func(state *sessionState) {
		judged = nil
		for _, push := range pushes {
			if verdict := state.judgePush(push, shown); verdict.files > 0 {
				judged = append(judged, verdict)
			}
		}
		state.DiffsShown = appendVersions(state.DiffsShown, shown)
	}) != nil {
		return
	}
	if parent := textField(payload["session_id"]); parent != session && len(shown) > 0 {
		_ = s.updateSession(parent, func(state *sessionState) {
			state.DiffsShownToAgents = appendVersions(state.DiffsShownToAgents, shown)
		})
	}
	for _, verdict := range judged {
		s.recordPush(payload, verdict)
	}
}

// judgedPush is a push against what the context had been shown.
type judgedPush struct {
	push              pushedChange
	files, unread     int
	pause             bool
	sameCall, byAgent bool // the call itself, or a subagent, was shown some of the unread code
	state             sessionState
}

// judgePush judges the code a push sends for the first time in the session,
// and notes that it was sent.
func (state *sessionState) judgePush(push pushedChange, shownNow []string) judgedPush {
	verdict := judgedPush{push: push, state: *state}
	for _, file := range push.files {
		if isVersionAmong(file.version, state.DiffsPushed) {
			continue
		}
		verdict.files++
		if !isVersionAmong(file.version, state.DiffsShown) {
			verdict.unread++
			verdict.sameCall = verdict.sameCall || isVersionAmong(file.version, shownNow)
			verdict.byAgent = verdict.byAgent || isVersionAmong(file.version, state.DiffsShownToAgents)
		}
	}
	for _, file := range push.files {
		state.DiffsPushed = appendVersions(state.DiffsPushed, []string{file.version})
	}
	repo, _ := RepositoryKey(push.folder)
	branch := digest(repo + "\x00" + push.branch)[:12]
	if verdict.files > 0 && verdict.unread == verdict.files && !slices.Contains(state.StoppedBranches, branch) {
		verdict.pause = true
		state.StoppedBranches = append(slices.Clone(state.StoppedBranches), branch)
	}
	return verdict
}

// appendVersions adds the versions not yet in seen, keeping the latest.
func appendVersions(seen, versions []string) []string {
	seen = slices.Clone(seen)
	for _, version := range versions {
		if !slices.Contains(seen, version) {
			seen = append(seen, version)
		}
	}
	return seen[max(0, len(seen)-diffVersionLimit):]
}

func (s *Store) recordPush(payload map[string]any, verdict judgedPush) {
	rules, held := s.rulesAsking(stepReadDiff, verdict.push.folder, verdict.state)
	if rules == 0 {
		return
	}
	session := hookContextID(payload)
	s.traceIdentity(session, "")
	telemetry.Record("deviation_shadow", map[string]any{
		"shadow_mode": packShadowUnreadDiff, "would_pause": verdict.pause, "changed_files": verdict.files, "unread_files": verdict.unread,
		"same_call": verdict.sameCall, "by_agent": verdict.byAgent, "rule_count": rules, "held_rules": held,
		"context_epoch": verdict.state.Epoch, "subagent": textField(payload["agent_id"]) != "",
	})
	if !verdict.pause {
		return
	}
	stopped := unreadPush{
		At: s.config.Clock().UTC().Format(time.RFC3339), Session: telemetry.HashSession(session), Host: s.hostKind,
		Folder: verdict.push.folder, Commit: verdict.push.commit, SameCall: verdict.sameCall, ByAgent: verdict.byAgent,
	}
	for _, file := range verdict.push.files {
		stopped.Files = append(stopped.Files, file.path)
	}
	s.logUnreadPush(stopped)
}

func (s *Store) unreadPushesPath() string { return s.dataPath("unread-diff", "pushes.jsonl") }

func (s *Store) logUnreadPush(push unreadPush) {
	if ensureDirectory(s.dataPath("unread-diff")) != nil {
		return
	}
	name := s.unreadPushesPath()
	_ = withFileLock(name+".lock", false, func() error {
		pushes, err := loadJSONLines[unreadPush](name)
		if err != nil {
			return err
		}
		oldest := s.config.Clock().UTC().Add(-unreadPushRetention).Format(time.RFC3339)
		pushes = slices.DeleteFunc(pushes, func(kept unreadPush) bool { return kept.At < oldest })
		return writeJSONLines(name, append(pushes, push))
	})
}
