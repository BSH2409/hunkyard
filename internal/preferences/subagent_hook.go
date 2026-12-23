package preferences

import (
	"encoding/json"
	"io"
	"os"
	"strings"
)

func hookContextID(payload map[string]any) string {
	session := textField(payload["session_id"])
	if agent := textField(payload["agent_id"]); session != "" && agent != "" {
		return "subagent:" + digest(session) + ":" + digest(agent)
	}
	return session
}

func (s *Store) subagentStartHook(input io.Reader, output io.Writer) {
	response := map[string]any{}
	defer func() { _ = json.NewEncoder(output).Encode(response) }()
	payload := readHookPayload(input)
	if textField(payload["session_id"]) == "" || textField(payload["agent_id"]) == "" || os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
		s.trace.skip()
		return
	}
	cwd := textField(payload["cwd"])
	repo, err := RepositoryKey(cwd)
	if err != nil {
		s.trace.fail(errorClass(err))
		return
	}
	session := hookContextID(payload)
	s.traceIdentity(session, repo)
	s.joinWordingTrial(textField(payload["session_id"]))
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		if err != nil {
			s.trace.fail(errorClass(err))
		}
		return
	}
	selection := selectCore(s.deliverableRules(current.Rules.rules, cwd, repo), repo)
	hint := s.subagentPackTopics(textField(payload["agent_type"]), repo, cwd)
	context := strings.TrimSpace(selection.Text + "\n\n" + hint)
	if context == "" {
		s.trace.skip()
		return
	}
	if len(selection.rules) > 0 {
		_ = s.updateSession(session, func(state *sessionState) {
			state.noteExposures(selection.rules, "core")
			state.noteLoads(reasonsFor(selection.RuleIDs, "subagent start"))
		})
	}
	s.recordDelivery("subagent_start", selection, s.deliveryMode())
	response["hookSpecificOutput"] = map[string]any{"hookEventName": "SubagentStart", "additionalContext": context}
}

func (s *Store) subagentPackTopics(agentType, repo, cwd string) string {
	if packPromptDelivery() == packPromptPush {
		return ""
	}
	pack, topic := "", ""
	_, role, qualified := strings.Cut(strings.ToLower(agentType), ":")
	if !qualified {
		role = strings.ToLower(agentType)
	}
	switch role {
	case "plan", "planner":
		pack, topic = "shared-planning", "requirements"
	case "review", "reviewer", "code-reviewer":
		pack, topic = "shared-reviews", "review"
	case "explore", "debugger":
		pack, topic = "shared-investigation", "debugging"
	}
	if pack != "" && s.loadPackRegistry().Packs[pack].promptTopicBlock(topic, repo, func() workingPlace { return s.workingPlace(cwd) }) == "" {
		return "Pack topic for this role: `" + s.packShowCommand(pack+" --topic "+topic) + "`"
	}
	return s.packIndex(repo, cwd)
}
