package preferences

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/strictjson"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// hook runs one host hook event and returns the process exit code.
func (s *Store) hook(event string, input io.Reader, output, errorOutput io.Writer) int {
	s.workingPlaces = &sync.Map{}
	defer func() { s.workingPlaces = nil }()
	switch event {
	case "PostToolUse", "PostToolUseFailure":
		s.postToolUseHook(event, readHookPayload(input), output)
		return 0
	case "PostModelRequest":
		if s.hostKind == "codex" && telemetry.Enabled() && modelRequestTelemetryEnabled() {
			s.recordModelRequest(readHookPayload(input))
		}
		_, _ = io.WriteString(output, "{}\n")
		return 0
	}
	start := time.Now()
	s.trace = &hookTrace{outcome: "ok"}
	defer func() {
		s.recordHook(event, start, s.trace)
		s.trace = nil
		if event == "SessionStart" {
			// The one in-process sweep a hook may run, at most once a day.
			telemetry.SweepIfStale()
		}
	}()
	// Agent turns keep the session's reviews from pausing: a prompt or a tool
	// call means the agent is working, Stop means it finished.
	if state := map[string]string{"UserPromptSubmit": "turn", "PreToolUse": "turn", "Stop": "idle"}[event]; state != "" {
		data, _ := io.ReadAll(io.LimitReader(input, 1024*1024+1))
		var payload struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(data, &payload)
		s.traceIdentity(payload.SessionID, "")
		s.reportTurn(payload.SessionID, state)
		input = bytes.NewReader(data)
	}
	if event == "SessionStart" || event == "SubagentStart" || event == "UserPromptSubmit" || event == "PreToolUse" || event == "Stop" {
		var tooNew *StoreTooNewError
		if _, err := s.loadStoreFormat(); errors.As(err, &tooNew) {
			s.trace.fail(errorClass(err))
			response := map[string]any{"continue": true}
			if event == "SessionStart" {
				response["systemMessage"] = tooNew.Error()
			}
			_ = json.NewEncoder(output).Encode(response)
			return 0
		}
	}
	return s.dispatchHook(event, input, output, errorOutput)
}

func (s *Store) dispatchHook(event string, input io.Reader, output, errorOutput io.Writer) int {
	switch event {
	case "ReviewWake":
		return s.reviewWakeHook(input, errorOutput)
	case "Interrupt":
		s.interruptHook(input, output)
	case "UserPromptSubmit":
		s.promptSubmitHook(input, output, errorOutput)
	case "SessionStart":
		s.sessionStartHook(input, output)
	case "SubagentStart":
		s.subagentStartHook(input, output)
	case "PreToolUse":
		s.preToolUseHook(input, output)
	case "Stop":
		s.stopHook(input, output)
	default:
		s.trace.skip()
		_ = json.NewEncoder(output).Encode(map[string]any{"continue": true})
	}
	return 0
}

func readHookPayload(input io.Reader) map[string]any {
	data, err := io.ReadAll(io.LimitReader(input, 1024*1024+1))
	if err != nil || len(data) > 1024*1024 {
		return nil
	}
	var payload map[string]any
	if strictjson.Decode(data, &payload) != nil {
		return nil
	}
	return payload
}

// sessionStartLimit keeps the session-start text whole: Claude Code replaces
// hook output over 10,000 characters with a short preview.
const sessionStartLimit = 9500

// standingNote opens every session and every context after a compaction. It
// is the one text both hosts keep in view, so it says what Hunkyard is for;
// the skill and each command's output carry the steps.
const standingNote = "Hunkyard is installed on this machine as the `hunkyard` command. It has two uses. Review: the user reads a diff, plan, web page or HTML file in the browser and comments inline; it opens only when the user asks for it. Preferences: when the user corrects the work or states a convention that applies beyond this task, their words are saved as a rule. The `hunkyard` skill covers both, and each command prints its next step."

func (s *Store) sessionStartHook(input io.Reader, output io.Writer) {
	response := map[string]any{"continue": true}
	defer func() { _ = json.NewEncoder(output).Encode(response) }()
	payload := readHookPayload(input)
	if payload == nil || os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
		s.trace.skip()
		return
	}
	cwd, session := textField(payload["cwd"]), textField(payload["session_id"])
	repo, err := RepositoryKey(cwd)
	if err != nil {
		s.trace.fail(errorClass(err))
		return
	}
	s.traceIdentity(session, repo)
	s.joinWordingTrial(session)
	s.syncRepositoryPack(cwd, repo)
	current, err := s.loadCurrent()
	if err != nil {
		s.trace.fail(errorClass(err))
		return
	}
	var rules []rule
	if current != nil {
		rules = s.deliverableRules(current.Rules.rules, cwd, repo)
	}
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	s.startAutoJobsIfDue(current, global)
	selection := selectCore(rules, repo)
	opening := []string{standingNote}
	for _, notice := range s.ownedReviewNotices(session) {
		opening = append(opening, notice.sessionStartLine())
	}
	before := strings.Join(opening, "\n")
	after := ""
	if index := s.packIndex(repo, cwd); index != "" {
		after = "\n\n" + index
	}
	if health := s.healthLine(current, global.PreferencesMaintenance); health != "" {
		after += "\n" + health
	}
	room := sessionStartLimit - utf8.RuneCountInString(before+after) - len("\n\n")
	kept := s.recordSessionStart(session, textField(payload["source"]), selection, rules, repo, room)
	if len(kept) > 0 {
		selection.rules = append(slices.Clone(selection.rules), kept...)
		selection.Text = selectionText(selection.rules)
		selection.EstimatedTokens = estimatedTokens(selection.Text)
	}
	s.recordDelivery("session_start", selection, s.deliveryMode())
	text := before
	if selection.Text != "" {
		text += "\n\n" + selection.Text
	}
	response["hookSpecificOutput"] = map[string]any{"hookEventName": "SessionStart", "additionalContext": text + after}
	if payload["source"] == "compact" && len(selection.rules) > 0 {
		s.announce(response, rulesRestored, len(selection.rules), session, "")
	}
}

// recordSessionStart notes the core rules as shown and returns the rules to
// send with them, as many as fit in room characters. In ranked delivery a
// compacted or cleared context also starts a new epoch.
func (s *Store) recordSessionStart(session, source string, core Selection, rules []rule, repo string, room int) []rule {
	startsEpoch := s.deliveryMode() == deliveryRanked && (source == "compact" || source == "clear")
	standing := s.standingRules(rules, repo)
	if session == "" || len(core.rules) == 0 && len(standing) == 0 && !startsEpoch {
		return nil
	}
	var kept []rule
	_ = s.updateSession(session, func(state *sessionState) {
		if startsEpoch {
			state.startEpoch(s.config.Clock().UTC().Format(time.RFC3339))
		}
		kept = state.noteContextStart(rules, core.rules, standing, repo, startsEpoch, room)
		state.noteLoads(reasonsFor(core.RuleIDs, "core (session start)"))
	})
	return kept
}

// healthLine tells the agent when preference work needs attention, one
// line each: pending observations and when maintenance runs next, a failed
// maintenance run or a failed auto polish; the inbox items waiting in the
// Yard; and, while auto polish is off and has work, the tip to turn it on.
func (s *Store) healthLine(current *generation, maintenance config.PreferencesMaintenance) string {
	schedule := s.runSchedule(current, maintenance)
	parts := []string{}
	if failed := schedule.Maintenance.Failed; failed != "" {
		parts = append(parts, fmt.Sprintf("%d observations pending; maintenance failed (%s)", schedule.Pending, failed))
	} else if schedule.Pending > 0 {
		parts = append(parts, fmt.Sprintf("%d observations pending; maintenance %s", schedule.Pending, schedule.Maintenance.Next))
	}
	if polish := s.lastAutoPolish(); schedule.Polish.Failed != "" {
		parts = append(parts, fmt.Sprintf("auto polish %s (%s), next %s", polish.Outcome, polish.ErrorClass, schedule.Polish.Next))
	}
	lines := []string{}
	if len(parts) > 0 {
		lines = append(lines, "Hunkyard preferences: "+strings.Join(parts, "; ")+".")
	}
	items := generationRules(current)
	if inbox := s.sessionInbox(current, items).line(); inbox != "" {
		lines = append(lines, inbox)
	}
	if tip := autoPolishTip(maintenance, items, s.lastAutoPolish()); tip != "" {
		lines = append(lines, tip)
	}
	return strings.Join(lines, "\n")
}

//nolint:gocyclo // Validation, selection, session state, and capture share one advisory hook boundary.
func (s *Store) promptSubmitHook(input io.Reader, output, errorOutput io.Writer) {
	response := map[string]any{"continue": true}
	health := map[string]any{"capture_action": "not_attempted", "context_emitted": false, "payload_fields": []string{}}
	defer func() {
		_ = json.NewEncoder(output).Encode(response)
		if os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
			return
		}
		if info, err := os.Lstat(s.dataPath()); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			health["last_seen_at"] = s.config.Clock().UTC().Format(time.RFC3339)
			if data, err := canonicalJSON(health); err == nil {
				_ = atomicReplace(s.dataPath("hook-health.json"), append(data, '\n'))
			}
		}
	}()
	if os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
		s.trace.skip()
		return
	}
	diagnose := func(code string) {
		class := "unknown"
		if code == "malformed_input" || code == "input_too_large" {
			class = "invalid_payload"
		}
		s.trace.fail(class)
		health["last_error_code"] = code
		_ = json.NewEncoder(errorOutput).Encode(map[string]any{"timestamp": s.config.Clock().UTC().Format(time.RFC3339), "error_class": "LearnPreferences::ValidationError", "error_code": code})
	}
	data, err := io.ReadAll(io.LimitReader(input, 1024*1024+1))
	if err != nil {
		diagnose("internal_error")
		return
	}
	if len(data) > 1024*1024 {
		diagnose("input_too_large")
		return
	}
	var payload map[string]any
	if strictjson.Decode(data, &payload) != nil || payload == nil || payload["hook_event_name"] != "UserPromptSubmit" {
		diagnose("malformed_input")
		return
	}
	for _, key := range []string{"session_id", "cwd", "prompt"} {
		if _, ok := payload[key].(string); !ok {
			diagnose("malformed_input")
			return
		}
	}
	for _, key := range []string{"turn_id", "transcript_path"} {
		if payload[key] != nil {
			if _, ok := payload[key].(string); !ok {
				diagnose("malformed_input")
				return
			}
		}
	}
	fields := []string{}
	for key := range payload {
		if slices.Contains(strings.Fields("hook_event_name session_id turn_id cwd prompt transcript_path model permission_mode agent_id agent_type"), key) {
			fields = append(fields, key)
		}
	}
	sort.Strings(fields)
	health["payload_fields"] = fields
	cwd := textField(payload["cwd"])
	prompt := textField(payload["prompt"])
	repo, err := RepositoryKey(cwd)
	if err != nil {
		diagnose("internal_error")
		return
	}
	authored := userAuthoredText(prompt)
	session := textField(payload["session_id"])
	s.traceIdentity(session, repo)
	s.joinWordingTrial(session)
	mode := s.deliveryMode()
	ranked := mode == deliveryRanked
	health["delivery_mode"] = mode
	var recovered []rule
	if ranked {
		recovered = s.recoverCompaction(payload, session, repo)
	}
	state := s.loadSession(session)
	interrupted := !isTrivialPrompt(authored) && (state.InterruptedAt != "" || s.hostKind == "claude" && transcriptShowsInterrupt(s.transcriptTail(payload), session, authored))
	context := NeighboringContext{}
	_, _, capture := analyzeSignals(authored)
	if capture || interrupted {
		context = s.transcriptContext(payload)
	}
	commitRequested := requestsCommit(authored)
	turned := false
	var shown []rule
	var selection Selection
	var selectionErr error
	var rules []rule
	var query string
	packMode, shadowModes := packPromptDeliveryConfig()
	options := selectionOptions{packMode: packMode, repoLanguages: repositoryLanguages(cwd)}
	if ranked {
		options.held, options.budget = state.isPresent, rankedPromptBudgetTokens
	}
	overflow := ""
	asDelivered := func(picked Selection) Selection {
		if ranked {
			return deltaSelection(picked, state, query)
		}
		return stickySelection(rules, picked, state.InjectedRuleIDs, query)
	}
	deliver := func(picked Selection) {
		selection = asDelivered(picked)
		if ranked {
			overflow = overflowNotice(picked.OmittedCount, picked.omittedSurfaces)
		} else if selectionErr == nil {
			shadow := deltaSelection(picked, state, query)
			health["shadow_rule_count"] = len(shadow.RuleIDs)
			health["shadow_tokens"] = shadow.EstimatedTokens
		}
		shown = selection.rules
		health["emitted_tokens"] = selection.EstimatedTokens
	}
	if !isTrivialPrompt(authored) {
		turned = true
		state.Turn++
		query = authored + " " + context.PreviousUserRequest
		var picked Selection
		options.placed = s.loadPackRegistry().placements()
		rules, picked, selectionErr = s.promptPick(query, repo, cwd, options)
		deliver(picked)
	}
	reply := context.AgentResponse
	replyRead := reply != "" || capture || interrupted
	previousReply := func() string {
		if !replyRead {
			reply, replyRead = s.transcriptContext(payload).AgentResponse, true
		}
		return reply
	}
	if packTypesPushed(packMode) && selectionErr == nil && authored != "" {
		pick := s.pickByRequestType(packMode, repo, cwd, authored, previousReply(), rules)
		typed := slices.DeleteFunc(pick.rules, func(r rule) bool {
			return slices.Contains(selection.RuleIDs, textField(r["id"])) || ranked && state.isPresent(r)
		})
		if len(typed) > 0 {
			selection = prependedSelection(typed, "request type "+pick.kind, selection)
			shown = selection.rules
			health["emitted_tokens"] = selection.EstimatedTokens
		}
	}
	measureHints := telemetry.Enabled()
	hintStarted := time.Now()
	hints := s.evaluatePackHints(authored, repo, cwd, packMode, measureHints)
	turnID := textField(payload["turn_id"])
	deliveryArms, scoredMode := scoredDeliveryArms[packMode]
	arms := slices.Clone(deliveryArms)
	if measureHints {
		hints.record(packMode, turnID, state, hintStarted)
		scorable := slices.Contains(shadowModes, packShadowIntentModel)
		for _, mode := range shadowModes {
			if !slices.Contains(arms, mode) && (scorable || !slices.Contains(scoredByModel, mode)) {
				arms = append(arms, mode)
			}
		}
	}
	// A prompt with nothing the user typed, such as a background task's
	// notification, is not a request for any arm to answer.
	if len(arms) > 0 && selectionErr == nil && authored != "" {
		// A scored delivery chooses among every matching rule, so all of them
		// are live's picks: the model learns from them and the arms compare
		// with them.
		live := selection
		if scoredMode && turned {
			live = asDelivered(everyMatch(rules, query, repo, options))
		}
		picks := map[string][]string{ruleJudgeLiveArm: live.RuleIDs}
		if len(recovered) > 0 {
			picks[ruleJudgeRestored] = idsOf(recovered)
		}
		shadowRules := rules
		if shadowRules == nil {
			if current, err := s.loadCurrent(); err == nil && current != nil {
				shadowRules = s.deliverableRules(current.Rules.rules, cwd, repo)
			}
			options.placed = s.loadPackRegistry().placements()
		}
		armState, armOptions := state.withoutStanding(), options
		if ranked {
			armOptions.held = armState.isPresent
		}
		var signals *promptSignals
		modelKind := ""
		for _, shadowMode := range arms {
			armOptions.unmeasured = !slices.Contains(shadowModes, shadowMode)
			switch shadowMode {
			case packShadowIntent:
				picks[shadowMode], _ = s.recordRequestTypeShadow(shadowMode, repo, cwd, turnID, authored, previousReply(), armState, armOptions, shadowRules, live)
			case packShadowIntentModel:
				if measureHints && slices.Contains(shadowModes, packShadowIntentModel) {
					turn := turnSignals(s.transcriptTail(payload), session, authored, cwd, s.config.Clock())
					turn.Turn = state.Turn
					signals = &turn
				}
				picks[shadowMode], modelKind = s.recordRequestTypeShadow(shadowMode, repo, cwd, turnID, authored, previousReply(), armState, armOptions, shadowRules, live)
			case packShadowVectorPush, packShadowVectorKNN:
				picks[shadowMode] = s.recordVectorShadow(shadowMode, repo, turnID, authored, armState, armOptions, shadowRules, live)
			case packShadowEditRate, packShadowMissingStep, packShadowRerank, packShadowPastPrompts, packShadowIntentPersonal, packShadowIntentRerank:
			default:
				picks[shadowMode] = s.recordPackShadow(authored, repo, cwd, turnID, armState, armOptions, rules, query, live, hints, shadowMode)
			}
		}
		var model *rerankModel
		if scoredMode || slices.ContainsFunc(arms, func(mode string) bool { return slices.Contains(scoredByModel, mode) }) {
			loadStarted := time.Now()
			if model = s.loadRerankModel(); model != nil {
				if slices.Contains(arms, packShadowRerank) {
					picks[packShadowRerank] = s.recordScoredShadow(packShadowRerank, model.pick(picks, modelKind), model.Pairs, loadStarted, turnID, modelKind, armState, armOptions, shadowRules, live, picks)
				}
				if slices.Contains(arms, packShadowPastPrompts) {
					loadStarted = time.Now()
					if past := s.loadPastPrompts(); past != nil {
						chosen := past.pick(picks, modelKind, authored, shadowRules)
						picks[packShadowPastPrompts] = s.recordScoredShadow(packShadowPastPrompts, chosen, past.Pairs, loadStarted, turnID, modelKind, armState, armOptions, shadowRules, live, picks)
					}
				}
				personal := model.personalRatePicks(live.RuleIDs, shadowRules)
				intent, ran := picks[packShadowIntentModel]
				if ran && personal != nil && slices.Contains(arms, packShadowIntentPersonal) {
					picks[packShadowIntentPersonal] = slices.Concat(intent, personal)
				}
				if ran && slices.Contains(arms, packShadowIntentRerank) {
					picks[packShadowIntentRerank] = slices.Concat(intent, model.pickPersonal(picks, modelKind, shadowRules))
				}
			}
		}
		if signals != nil {
			s.logIntentPrompt(repo, cwd, session, authored, previousReply(), modelKind, signals, picks)
		}
		if scoredMode {
			scored := model.scoreDelivery(packMode, picks, modelKind, shadowRules)
			if ranked {
				scored.added = absentRules(scored.added, state)
			}
			if turned && scored.wanted != nil {
				options.wanted = scored.wanted
				deliver(selectPersona(promptRules(rules, options.placed, packMode), query, repo, options))
			}
			if len(scored.added) > 0 {
				selection = prependedSelection(scored.added, scored.reason, selection)
				shown = selection.rules
				health["emitted_tokens"] = selection.EstimatedTokens
			}
		}
	}
	if len(recovered) > 0 {
		selection = restoredSelection(recovered, selection)
		if index := s.packIndex(repo, cwd); index != "" {
			selection.Text += "\n" + index
		}
		health["emitted_tokens"] = selection.EstimatedTokens
	}
	if selectionErr == nil {
		s.recordDelivery("prompt", selection, mode)
	}
	if selectionErr != nil {
		diagnose("selection_failed")
		s.trace.fail(errorClass(selectionErr))
	} else if len(selection.RuleIDs) > 0 && selection.Text != "" {
		response["hookSpecificOutput"] = map[string]any{"hookEventName": "UserPromptSubmit", "additionalContext": selection.Text + overflow}
		if len(recovered) > 0 {
			s.announce(response, rulesRestored, len(recovered), session, prompt)
		} else {
			s.announce(response, rulesLoaded, len(selection.RuleIDs), session, prompt)
		}
		health["context_emitted"] = true
		health["selected_rule_count"] = len(selection.RuleIDs)
		health["omitted_rule_count"] = selection.OmittedCount
		state.InjectedRuleIDs = append(state.InjectedRuleIDs, selection.RuleIDs...)
		state.noteLoads(selection.Reasons)
	}
	if hints.text != "" {
		context := selection.Text + overflow
		if context != "" {
			context += "\n"
		}
		response["hookSpecificOutput"] = map[string]any{"hookEventName": "UserPromptSubmit", "additionalContext": context + hints.text}
		health["context_emitted"] = true
	}
	for _, cue := range []string{s.restateCue(authored, payload), s.correctionCue(authored, payload)} {
		if cue == "" {
			continue
		}
		context := textField(record(response["hookSpecificOutput"])["additionalContext"])
		response["hookSpecificOutput"] = map[string]any{"hookEventName": "UserPromptSubmit", "additionalContext": strings.TrimSpace(context + "\n\n" + cue)}
		health["context_emitted"] = true
	}
	if session != "" {
		injected := state.InjectedRuleIDs
		turnDigest := ""
		var baseline []string
		if len(s.diffChecksFor(repo)) != 0 {
			turnDigest = workingDiffDigest(cwd)
			for _, file := range changedFiles(cwd) {
				for _, line := range file.Added {
					baseline = append(baseline, line.key())
				}
			}
		}
		_ = s.updateSession(session, func(stored *sessionState) {
			stored.InjectedRuleIDs = append(stored.InjectedRuleIDs, injected...)
			stored.noteLoads(state.LoadReasons)
			if turned {
				stored.Turn++
			}
			for _, r := range shown {
				via := "prompt"
				if isCoreRule(r) {
					via = "core"
				}
				stored.noteExposures([]rule{r}, via)
			}
			stored.CommitRequested = stored.CommitRequested || commitRequested
			stored.TurnDiffDigest = turnDigest
			stored.TurnAddedLines = baseline
			if interrupted {
				stored.InterruptedAt = ""
			}
		})
	}
	if authored == "" || (capture || interrupted) && s.isScriptedPrompt(payload) {
		health["capture_action"] = "ignored"
		return
	}
	result, err := s.capture(CaptureInput{Feedback: authored, Source: "hook", CWD: cwd, RepoKey: repo, SessionID: textField(payload["session_id"]), TurnID: textField(payload["turn_id"]), Context: context, Interrupted: interrupted}, true)
	if err != nil {
		diagnose("capture_failed")
		s.trace.fail(errorClass(err))
	} else {
		health["capture_action"] = result.Action
		if result.Action == "created" {
			s.announce(response, correctionNoted, 0, session, prompt)
		}
	}
}

// hostInsertedBlocks match text the host adds to a prompt on the user's
// behalf (background task results, slash-command expansions, reminders,
// pasted documents). Their wording is not the user's, so it must not count
// as correction or durable-preference evidence.
var hostInsertedBlocks = func() []*regexp.Regexp {
	tags := strings.Fields("task-notification system-reminder command-message command-name command-args local-command-stdout local-command-stderr local-command-caveat bash-input bash-stdout bash-stderr pasted_content environment_context user_instructions")
	blocks := make([]*regexp.Regexp, 0, len(tags))
	for _, tag := range tags {
		blocks = append(blocks, regexp.MustCompile(`(?s)<`+tag+`(?:\s[^>]*)?>.*?</`+tag+`(?:\s[^>]*)?>`))
	}
	return blocks
}()

// userAuthoredText returns the prompt with host-inserted blocks removed, or
// "" when nothing the user typed remains.
func userAuthoredText(prompt string) string {
	for _, block := range hostInsertedBlocks {
		prompt = block.ReplaceAllString(prompt, " ")
	}
	return strings.TrimSpace(prompt)
}

// isScriptedPrompt reports whether a program or another agent wrote the
// prompt: claude -p and the Agent SDK, codex exec, or a Codex subagent's
// parent. Codex keeps no transcript only for codex exec --ephemeral. A prompt
// whose origin the host does not show counts as typed.
func (s *Store) isScriptedPrompt(payload map[string]any) bool {
	if s.hostKind == "claude" {
		return strings.HasPrefix(os.Getenv("CLAUDE_CODE_ENTRYPOINT"), "sdk-")
	}
	if transcript, sent := payload["transcript_path"]; sent && transcript == nil {
		return s.hostKind == "codex"
	}
	file, header := s.openTranscript(payload)
	if file == nil {
		return false
	}
	file.Close()
	source := record(header["payload"])["source"]
	return source == "exec" || record(source)["subagent"] != nil
}

var harnessMessage = regexp.MustCompile(`^(?:<environment_context>|<user_instructions>|<local-command-|<command-name>|<system-reminder>|# AGENTS\.md instructions)`)

// openTranscript opens the host transcript named in the payload and decodes
// its first entry, only when it is a regular file the user owns, inside a
// known host directory, and recorded for the same session.
//
//nolint:gocyclo // Transcript confinement and advisory failure handling share one bounded input boundary.
func (s *Store) openTranscript(payload map[string]any) (*os.File, map[string]any) {
	name := textField(payload["transcript_path"])
	cwd := textField(payload["cwd"])
	session := textField(payload["session_id"])
	if !filepath.IsAbs(name) || filepath.Ext(name) != ".jsonl" || filepath.Clean(name) != name {
		return nil, nil
	}
	roots := []string{s.config.Root, filepath.Join(cwd, ".codex"), filepath.Join(cwd, ".claude")}
	if codex, err := hostHome("CODEX_HOME", ".codex"); err == nil {
		roots = append(roots, codex)
	}
	if claude, err := hostHome("CLAUDE_CONFIG_DIR", ".claude"); err == nil {
		roots = append(roots, filepath.Join(claude, "projects"))
	}
	allowed := false
	for _, root := range roots {
		root, err := filepath.Abs(root)
		if err == nil && strings.HasPrefix(name, root+string(filepath.Separator)) {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, nil
	}
	resolved, err := filepath.EvalSymlinks(name)
	if err != nil || resolved != name {
		return nil, nil
	}
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !ownedFile(info) {
		return nil, nil
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, nil
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		file.Close()
		return nil, nil
	}
	first, _ := bufio.NewReaderSize(file, 256*1024).ReadSlice('\n')
	var header map[string]any
	if strictjson.Decode(first, &header) == nil {
		recorded := textField(header["sessionId"])
		if header["type"] == "session_meta" {
			recorded = textField(record(header["payload"])["id"])
		}
		if recorded != "" && recorded != session {
			file.Close()
			return nil, nil
		}
	}
	return file, header
}

// transcriptTail reads the last 256 KiB of the transcript.
func (s *Store) transcriptTail(payload map[string]any) []byte {
	file, _ := s.openTranscript(payload)
	if file == nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil
	}
	offset := max(info.Size()-256*1024, 0)
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, 256*1024))
	if err != nil {
		return nil
	}
	if offset > 0 {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		} else {
			return nil
		}
	}
	return data
}

//nolint:gocyclo // Host transcript formats and message filtering are parsed in one bounded pass.
func (s *Store) transcriptContext(payload map[string]any) NeighboringContext {
	var empty NeighboringContext
	session := textField(payload["session_id"])
	data := s.transcriptTail(payload)
	if data == nil {
		return empty
	}
	type message struct{ role, text string }
	messages := []message{}
	for _, line := range bytes.Split(data, []byte("\n")) {
		var entry map[string]any
		if strictjson.Decode(line, &entry) != nil || entry == nil {
			continue
		}
		if recorded := textField(entry["sessionId"]); recorded != "" && recorded != session {
			continue
		}
		if entry["isMeta"] == true || entry["isSidechain"] == true || entry["isCompactSummary"] == true {
			continue
		}
		var content map[string]any
		switch entry["type"] {
		case "response_item":
			content = record(entry["payload"])
		case "user", "assistant":
			content = record(entry["message"])
		case "message":
			content = entry
		}
		if content == nil || !slices.Contains([]string{"user", "assistant"}, textField(content["role"])) {
			continue
		}
		text := textField(content["content"])
		if blocks, ok := content["content"].([]any); ok {
			parts := []string{}
			for _, block := range blocks {
				value := record(block)
				if slices.Contains([]string{"text", "input_text", "output_text"}, textField(value["type"])) {
					if part, ok := value["text"].(string); ok {
						parts = append(parts, part)
					}
				}
			}
			text = strings.Join(parts, "\n")
		}
		if textField(content["role"]) == "user" {
			text = userAuthoredText(text)
		}
		if text != "" && !harnessMessage.MatchString(strings.TrimLeft(text, " \t\r\n")) {
			messages = append(messages, message{textField(content["role"]), text})
		}
	}
	if len(messages) > 40 {
		messages = messages[len(messages)-40:]
	}
	for len(messages) > 0 && messages[len(messages)-1].role == "user" && normalize(messages[len(messages)-1].text) == normalize(userAuthoredText(textField(payload["prompt"]))) {
		messages = messages[:len(messages)-1]
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].role != "user" {
			continue
		}
		parts := []string{}
		for _, m := range messages[i+1:] {
			if m.role == "assistant" {
				parts = append(parts, m.text)
			}
		}
		if len(parts) > 3 {
			parts = parts[len(parts)-3:]
		}
		if len(parts) == 0 {
			return empty
		}
		if context := sanitizeContext(NeighboringContext{Source: "transcript", PreviousUserRequest: messages[i].text, AgentResponse: strings.Join(parts, "\n")}); context != nil {
			return *context
		}
		return empty
	}
	return empty
}

func (s *Store) unprocessedCount(current *generation) int {
	data, err := regularFile(s.dataPath("observations", "pending.jsonl"))
	if err != nil {
		return 0
	}
	processed := map[string]bool{}
	if current != nil {
		for _, id := range current.ProcessedIDs {
			processed[id] = true
		}
	}
	count := 0
	for _, line := range bytes.Split(data, []byte("\n")) {
		var entry struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.ID != "" && !processed[entry.ID] {
			count++
		}
	}
	return count
}

// A pull request or a merge needs a commit and a push, so asking for one
// asks for them too.
var commitIntent = regexp.MustCompile(`(?i)\b(?:commit|push)\b|\b(?:open|create|raise|make|submit|send)\s+(?:a\s+|the\s+|an\s+)?(?:pr|pull\s+request|merge\s+request)\b|\bmerge\s+(?:it|this|that|them|the\s+(?:pr|branch|pull\s+request)|into|back)\b|\band\s+merge\b`)

// Negation reaches the action word only across whitespace-separated words,
// so "No, just commit it" is a request while "don't commit yet" is not.
var negatedCommit = regexp.MustCompile(`(?i)\b(?:don'?t|do\s+not|never|no|not|without|stop|avoid)\b(?:\s+\w+){0,2}?\s+(?:commit|push|merge|open|create|raise|make|submit|send|pr|pull)\w*`)
var commitNoun = regexp.MustCompile(`(?i)\b(?:the|a|an|this|that|last|previous|latest|each|every|my|your|its|initial|first)\s+(?:commit|push)(?:es|s)?\b`)

// commitVerbPhrase is "make a commit"-style wording: the noun form of a
// request, which commitNoun would otherwise remove as a mere mention.
var commitVerbPhrase = regexp.MustCompile(`(?i)\b(?:make|create|do|add)\s+(?:a|an|the|new)\s+commit\b`)

// forgetToCommit is the reminder form ("don't forget to commit"), a request
// despite its negation.
var forgetToCommit = regexp.MustCompile(`(?i)\b(?:don'?t|do\s+not)\s+forget\s+to\b`)

// requestsCommit reports whether the user asked for a commit or push, as
// opposed to forbidding one ("don't commit yet") or mentioning one ("the
// last commit broke tests").
func requestsCommit(authored string) bool {
	text := forgetToCommit.ReplaceAllString(authored, " ")
	text = negatedCommit.ReplaceAllString(text, " ")
	if commitVerbPhrase.MatchString(text) {
		return true
	}
	text = commitNoun.ReplaceAllString(text, " ")
	return commitIntent.MatchString(text)
}

// isTrivialPrompt reports short acknowledgements ("next", "status?") that
// carry no topic, so no preferences need loading for them.
func isTrivialPrompt(authored string) bool {
	if len(strings.Fields(authored)) >= 4 {
		return false
	}
	if _, _, correction := analyzeSignals(authored); correction {
		return false
	}
	for _, pattern := range personaSurfacePatterns {
		if pattern.MatchString(authored) {
			return false
		}
	}
	return true
}

// promptPick loads the live rules and selects those matching the prompt.
// Both deliveries derive what they send from this one pick.
func (s *Store) promptPick(query, repo, cwd string, options selectionOptions) ([]rule, Selection, error) {
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return nil, Selection{}, err
	}
	if options.placed == nil {
		options.placed = s.loadPackRegistry().placements()
	}
	if options.packMode == "" {
		options.packMode = packPromptDelivery()
	}
	rules := s.deliverableRules(current.Rules.rules, cwd, repo)
	return rules, selectPersona(promptRules(rules, options.placed, options.packMode), query, repo, options), nil
}

// promptRules leaves out the pack rules that load on edits only: a prompt
// about a topic does not bring in a pack file declared for editing.
func promptRules(rules []rule, placed map[string]packPlacement, mode string) []rule {
	return slices.DeleteFunc(slices.Clone(rules), func(r rule) bool {
		tier := placed[textField(r["id"])].file.Tier
		return tier == packTierEdit || tier == packTierPrompt && mode != packPromptPush && r["origin"] == "team_pack"
	})
}

// stickySelection is the classic delivery: the pick plus every non-core
// rule injected earlier in the session, so a rule never drops out mid-task.
// Core rules were loaded at SessionStart and stay in the conversation.
func stickySelection(rules []rule, picked Selection, injected []string, query string) Selection {
	chosen := map[string]bool{}
	for _, id := range picked.RuleIDs {
		chosen[id] = true
	}
	sticky := map[string]bool{}
	for _, id := range injected {
		sticky[id] = true
	}
	var selected []rule
	for _, r := range rules {
		id := textField(r["id"])
		if isCoreRule(r) && sticky[id] {
			continue
		}
		if chosen[id] || sticky[id] && (r["status"] == "active" || r["status"] == "core") {
			selected = append(selected, r)
		}
	}
	return explainedSelection(selected, picked.OmittedCount, query, chosen)
}

// deltaSelection is the ranked delivery: the pick without the rules the
// current context already holds.
func deltaSelection(picked Selection, state sessionState, query string) Selection {
	return explainedSelection(absentRules(picked.rules, state), picked.OmittedCount, query, nil)
}

// explainedSelection renders rules with a load reason each; a nil chosen
// set means every rule matched the prompt.
func explainedSelection(selected []rule, omitted int, query string, chosen map[string]bool) Selection {
	ids := []string{}
	reasons := map[string]string{}
	surfaces := routedSurfaces(query)
	for _, r := range selected {
		id := textField(r["id"])
		ids = append(ids, id)
		reasons[id] = promptLoadReason(r, chosen == nil || chosen[id], surfaces)
	}
	if len(selected) == 0 {
		return Selection{RuleIDs: ids, OmittedCount: omitted}
	}
	text := selectionText(selected)
	return Selection{Text: text, RuleIDs: ids, OmittedCount: omitted, EstimatedTokens: estimatedTokens(text), Reasons: reasons, rules: selected}
}

// promptLoadReason explains a prompt-time selection: the prompt surface the
// rule matched, or that it stayed from an earlier turn.
func promptLoadReason(r rule, chosen bool, promptSurfaces []string) string {
	if !chosen {
		return "kept from earlier in this session"
	}
	for _, surface := range stringValues(r["surfaces"]) {
		if slices.Contains(promptSurfaces, surface) {
			return fmt.Sprintf("matched %q in your prompt", surface)
		}
	}
	if isCoreRule(r) {
		return "core (session start)"
	}
	return "matched your prompt"
}

var interruptMarkers = []string{"[Request interrupted by user", "The user doesn't want to proceed with this tool use"}

// transcriptShowsInterrupt reports whether the last user turn in a Claude
// transcript is an interruption or a rejected tool call.
func transcriptShowsInterrupt(data []byte, session, prompt string) bool {
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	skippedPrompt := false
	for i := len(lines) - 1; i >= 0; i-- {
		var entry map[string]any
		if strictjson.Decode(lines[i], &entry) != nil || entry["type"] != "user" {
			continue
		}
		if recorded := textField(entry["sessionId"]); recorded != "" && recorded != session {
			continue
		}
		text := string(lines[i])
		// The host may already have recorded the prompt being submitted.
		if !skippedPrompt && prompt != "" && strings.Contains(text, prompt) {
			skippedPrompt = true
			continue
		}
		for _, marker := range interruptMarkers {
			if strings.Contains(text, marker) {
				return true
			}
		}
		return false
	}
	return false
}

// interruptHook records a Codex interrupt so the user's next prompt counts
// as a correction. Codex honours only systemMessage here, so it prints {}.
func (s *Store) interruptHook(input io.Reader, output io.Writer) {
	defer func() { _, _ = output.Write([]byte("{}\n")) }()
	payload := readHookPayload(input)
	session := textField(payload["session_id"])
	if payload == nil || session == "" || os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
		s.trace.skip()
		return
	}
	s.traceIdentity(session, "")
	_ = s.updateSession(session, func(state *sessionState) {
		state.InterruptedAt = s.config.Clock().UTC().Format(time.RFC3339)
	})
	repo, _ := RepositoryKey(textField(payload["cwd"]))
	_ = s.recordActivity(ActivityEvent{Kind: activityInterrupted, RepoKey: repo, SessionKey: digest(session)})
}
