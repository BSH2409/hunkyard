package preferences

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// stopHook blocks the end of a turn once for unread review feedback, or once
// for the diff checks the turn's own lines fail.
func (s *Store) stopHook(input io.Reader, output io.Writer) {
	response := map[string]any{"continue": true}
	defer func() { _ = json.NewEncoder(output).Encode(response) }()
	payload := readHookPayload(input)
	if payload == nil || payload["stop_hook_active"] == true || os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
		s.trace.skip()
		return
	}
	defer s.suggestReview(response, payload)
	if reason := s.claimUnseenPublication(textField(payload["session_id"])); reason != "" {
		response["decision"] = "block"
		response["reason"] = reason
		s.announce(response, reviewDelivered, 0, textField(payload["session_id"]), reason)
		return
	}
	cwd, session := textField(payload["cwd"]), textField(payload["session_id"])
	repo, _ := RepositoryKey(cwd)
	s.traceIdentity(session, repo)
	checks := s.diffChecksFor(repo)
	if len(checks) == 0 {
		s.trace.skip()
		return
	}
	state := s.loadSession(session)
	current := workingDiffDigest(cwd)
	if current == state.TurnDiffDigest || current == state.StopBlockedTurn {
		return
	}
	existing := map[string]bool{}
	for _, key := range state.TurnAddedLines {
		existing[key] = true
	}
	changed := changedFiles(cwd)
	for i := range changed {
		changed[i].Added = slices.DeleteFunc(changed[i].Added, func(line AddedLine) bool { return existing[line.key()] })
	}
	var findings []string
	found, failures := s.diffFindings(checks, changed)
	defer func() { noteCheckFailures(response, failures) }()
	for _, finding := range found {
		findings = append(findings, fmt.Sprintf("%s:%d %s (%q)", finding.Path, finding.Line, finding.Message, finding.Directive))
	}
	if len(findings) == 0 {
		return
	}
	_ = s.updateSession(session, func(stored *sessionState) { stored.StopBlockedTurn = current })
	_ = s.recordActivity(ActivityEvent{Kind: activityBlocked, RepoKey: repo, SessionKey: digest(session), Detail: strings.Join(findings, "; ")})
	response["decision"] = "block"
	response["reason"] = "Before finishing, fix these preference violations:\n- " + strings.Join(findings, "\n- ")
	s.announce(response, checksFailed, 0, session, current)
}

// noteCheckFailures tells the user about checks that did not run. The turn
// ends anyway.
func noteCheckFailures(response map[string]any, failures []error) {
	if len(failures) == 0 {
		return
	}
	message := strings.TrimSpace(textField(response["systemMessage"]) + "\nHunkyard skipped a check that does not run: " + errors.Join(failures...).Error())
	response["systemMessage"] = message
}
