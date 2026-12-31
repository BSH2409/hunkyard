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
	"time"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/strictjson"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

func (s *Store) hook(event string, input io.Reader, output, errorOutput io.Writer) int {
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

// Claude Code replaces hook output over 10,000 characters with a short
// preview.
const sessionStartLimit = 9500

// It is the one text both hosts keep in view, so it says what Hunkyard is for;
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
	kept := s.recordSessionStart(session, textField(payload["source"]), selection, rules, repo, cwd, room)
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
func (s *Store) recordSessionStart(session, source string, core Selection, rules []rule, repo, cwd string, room int) []rule {
	startsEpoch := s.deliveryMode() == deliveryRanked && (source == "compact" || source == "clear")
	standing := s.standingRules(rules, repo, cwd)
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
	if global, _, _ := config.LoadConfigFile(config.GlobalConfigPath()); global.RuleLearningEnabled() {
		if status := s.learningStatus(global); status.State == learningStopped {
			lines = append(lines, status.line())
		}
	}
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
	authored := UserAuthoredText(prompt)
	session := textField(payload["session_id"])
	s.traceIdentity(session, repo)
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
	overflow := ""
	request := promptRequest{repo: repo, authored: authored, reply: context.AgentResponse, restored: recovered, options: selectionOptions{repoLanguages: repositoryLanguages(cwd)}}
	if ranked {
		request.options.held, request.options.budget = state.isPresent, rankedPromptBudgetTokens
	}
	deliver := func(picked Selection) {
		if ranked {
			selection = deltaSelection(picked, state, request.query)
			overflow = overflowNotice(picked.OmittedCount, picked.omittedSurfaces)
		} else {
			selection = stickySelection(request.rules, picked, state.InjectedRuleIDs, request.query)
			shadow := deltaSelection(picked, state, request.query)
			health["shadow_rule_count"] = len(shadow.RuleIDs)
			health["shadow_tokens"] = shadow.EstimatedTokens
		}
		shown = selection.rules
		health["emitted_tokens"] = selection.EstimatedTokens
	}
	learning := authored != "" && ruleLearningOn()
	if turned = !isTrivialPrompt(authored); turned || learning {
		request.rules, request.options.placed, selectionErr = s.promptCandidates(cwd, repo)
	}
	if turned {
		state.Turn++
		request.query = authored + " " + context.PreviousUserRequest
		if selectionErr == nil {
			deliver(matchPrompt(request))
		}
	}
	request.state = state
	if learning && selectionErr == nil {
		if !capture && !interrupted {
			request.reply = s.transcriptContext(payload).AgentResponse
		}
		choice := s.chooseRules(request)
		if turned && choice.how == choiceScored {
			request.options.sentApart = choice.rules
			deliver(matchPrompt(request))
		}
		apart := slices.DeleteFunc(choice.rules, func(r rule) bool { return slices.Contains(selection.RuleIDs, textField(r["id"])) })
		if len(apart) > 0 {
			selection = prependedSelection(apart, choice.reason, selection)
			shown = selection.rules
			health["emitted_tokens"] = selection.EstimatedTokens
		}
		choice.record(request.rules)
		s.logPrompt(request, session, choice, selection)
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
	measureHints := telemetry.Enabled()
	hintStarted := time.Now()
	hints := s.evaluatePackHints(authored, repo, cwd, measureHints)
	if measureHints {
		hints.record(textField(payload["turn_id"]), state, hintStarted)
	}
	if hints.text != "" {
		context := selection.Text + overflow
		if context != "" {
			context += "\n"
		}
		response["hookSpecificOutput"] = map[string]any{"hookEventName": "UserPromptSubmit", "additionalContext": context + hints.text}
		health["context_emitted"] = true
	}
	openingCue := s.interviewCue(authored, payload, &state)
	if openingCue == "" && !state.IsInterviewing {
		// It tells the agent not to wait, which an interview does.
		openingCue = s.restateCue(authored, payload)
	}
	for _, cue := range []string{openingCue, s.correctionCue(authored, payload)} {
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
		var start *turnStart
		if len(s.diffChecksFor(repo)) != 0 {
			root := repositoryRoot(cwd)
			turnDigest = workingDiffDigest(root)
			start = headPosition(root)
			for _, file := range changedFiles(root, "HEAD") {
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
			stored.TurnStart = start
			stored.IsInterviewing, stored.HasInterviewed = state.IsInterviewing, state.HasInterviewed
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

// The wording of text the host adds to a prompt is not the user's, so it must
// not count as correction or durable-preference evidence.
var hostInsertedBlocks = func() []*regexp.Regexp {
	tags := strings.Fields("task-notification system-reminder command-message command-name command-args local-command-stdout local-command-stderr local-command-caveat bash-input bash-stdout bash-stderr pasted_content environment_context user_instructions")
	blocks := make([]*regexp.Regexp, 0, len(tags))
	for _, tag := range tags {
		blocks = append(blocks, regexp.MustCompile(`(?s)<`+tag+`(?:\s[^>]*)?>.*?</`+tag+`(?:\s[^>]*)?>`))
	}
	return blocks
}()

func UserAuthoredText(prompt string) string {
	for _, block := range hostInsertedBlocks {
		prompt = block.ReplaceAllString(prompt, " ")
	}
	return strings.TrimSpace(prompt)
}

// Codex keeps no transcript only for codex exec --ephemeral. A prompt whose
// origin the host does not show counts as typed.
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

// The transcript is opened only when it is a regular file the user owns,
// inside a known host directory, and recorded for the same session.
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
			text = UserAuthoredText(text)
		}
		if text != "" && !harnessMessage.MatchString(strings.TrimLeft(text, " \t\r\n")) {
			messages = append(messages, message{textField(content["role"]), text})
		}
	}
	if len(messages) > 40 {
		messages = messages[len(messages)-40:]
	}
	for len(messages) > 0 && messages[len(messages)-1].role == "user" && normalize(messages[len(messages)-1].text) == normalize(UserAuthoredText(textField(payload["prompt"]))) {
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

// A pull request or a merge needs a commit and a push, so asking for one
// asks for them too.
var commitIntent = regexp.MustCompile(`(?i)\b(?:commit|push)\b|\b(?:open|create|raise|make|submit|send)\s+(?:a\s+|the\s+|an\s+)?(?:pr|pull\s+request|merge\s+request)\b|\bmerge\s+(?:it|this|that|them|the\s+(?:pr|branch|pull\s+request)|into|back)\b|\band\s+merge\b`)

// Negation reaches the action word only across whitespace-separated words,
// so "No, just commit it" is a request while "don't commit yet" is not.
var negatedCommit = regexp.MustCompile(`(?i)\b(?:don'?t|do\s+not|never|no|not|without|stop|avoid)\b(?:\s+\w+){0,2}?\s+(?:commit|push|merge|open|create|raise|make|submit|send|pr|pull)\w*`)
var commitNoun = regexp.MustCompile(`(?i)\b(?:the|a|an|this|that|last|previous|latest|each|every|my|your|its|initial|first)\s+(?:commit|push)(?:es|s)?\b`)

var commitVerbPhrase = regexp.MustCompile(`(?i)\b(?:make|create|do|add)\s+(?:a|an|the|new)\s+commit\b`)

var forgetToCommit = regexp.MustCompile(`(?i)\b(?:don'?t|do\s+not)\s+forget\s+to\b`)

func requestsCommit(authored string) bool {
	text := forgetToCommit.ReplaceAllString(authored, " ")
	text = negatedCommit.ReplaceAllString(text, " ")
	if commitVerbPhrase.MatchString(text) {
		return true
	}
	text = commitNoun.ReplaceAllString(text, " ")
	return commitIntent.MatchString(text)
}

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

func (s *Store) promptCandidates(cwd, repo string) ([]rule, map[string]packPlacement, error) {
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return nil, nil, err
	}
	return s.deliverableRules(current.Rules.rules, cwd, repo), s.loadPackRegistry().placements(), nil
}

func matchPrompt(request promptRequest) Selection {
	return selectPersona(promptRules(request.rules, request.options.placed), request.query, request.repo, request.options)
}

// promptRules leaves out the rules that load with an edit and those the agent
// reads with pack show.
func promptRules(rules []rule, placed map[string]packPlacement) []rule {
	return slices.DeleteFunc(withoutEditRules(rules, placed), func(r rule) bool {
		return r["origin"] == "team_pack" && placed[textField(r["id"])].file.Tier == packTierPrompt
	})
}

func withoutEditRules(rules []rule, placed map[string]packPlacement) []rule {
	return slices.DeleteFunc(slices.Clone(rules), func(r rule) bool { return placed[textField(r["id"])].file.Tier == packTierEdit })
}

// A rule injected earlier in the session is sent again, so it never drops out
// mid-task. Core rules were loaded at SessionStart and stay in the
// conversation.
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

func deltaSelection(picked Selection, state sessionState, query string) Selection {
	return explainedSelection(absentRules(picked.rules, state), picked.OmittedCount, query, nil)
}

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

// Codex honours only systemMessage here, so it prints {}.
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
