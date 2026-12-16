package preferences

import (
	"bytes"
	"cmp"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/strictjson"
)

// promptSignals is what happened around a logged prompt, kept with it so the
// request-type model can later be trained with and without each signal. It
// holds classes and surfaces, never command output, file contents or paths;
// the earlier prompts pass the same privacy filter as the prompt itself.
type promptSignals struct {
	PreviousPrompts []string `json:"previous_prompts,omitempty"` // newest first, at most two
	Commands        []string `json:"commands,omitempty"`         // the class of each shell command in the last turn
	Reads           []string `json:"reads,omitempty"`            // surfaces and extensions of files read or searched
	Edits           []string `json:"edits,omitempty"`            // surfaces and extensions of files edited
	Errors          int      `json:"errors,omitempty"`           // tool calls that failed
	TestFailed      bool     `json:"test_failed,omitempty"`
	GapSeconds      *int     `json:"gap_seconds,omitempty"` // since the previous prompt
	Turn            int      `json:"turn,omitempty"`
}

var commandClasses = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"git_commit", regexp.MustCompile(`\bgit\b[^|;&]*\bcommit\b`)},
	{"git_push", regexp.MustCompile(`\bgit\b[^|;&]*\b(?:push|merge|rebase|reset|cherry-pick)\b`)},
	{"git_read", regexp.MustCompile(`\bgit\b[^|;&]*\b(?:diff|log|show|status|blame|branch|fetch|worktree)\b`)},
	{"gh", regexp.MustCompile(`(?:^|[\s;&|(])gh\s`)},
	{"test", regexp.MustCompile(`\b(?:go test|rspec|pytest|npm (?:run )?test|bundle exec rspec|rails test|make (?:test|e2e)|playwright|jest|vitest|node --test|phpunit)\b`)},
	{"lint", regexp.MustCompile(`\b(?:golangci-lint|rubocop|eslint|gofmt|prettier|stylelint|ruff|mypy|tsc)\b`)},
	{"build", regexp.MustCompile(`\b(?:go build|make|npm (?:run )?build|bundle install|npm install|pip install|docker build)\b`)},
	{"migrate", regexp.MustCompile(`\b(?:db:migrate|rails db|rake db|migrate)\b`)},
	{"database", regexp.MustCompile(`\b(?:psql|mysql|mongo(?:sh)?|redis-cli|sqlite3|rails (?:c|console|runner|dbconsole))\b`)},
	{"remote", regexp.MustCompile(`\b(?:ssh|scp|rsync|ansible(?:-playbook)?|kubectl|terraform|aws|gcloud)\b`)},
	{"http", regexp.MustCompile(`\b(?:curl|wget)\b`)},
	{"container", regexp.MustCompile(`\b(?:docker|podman)\b`)},
	{"hunkyard", regexp.MustCompile(`\bhunkyard\b`)},
	{"search", regexp.MustCompile(`(?:^|[\s;&|(])(?:rg|grep|find|ls|tree|fd)\s`)},
	{"read", regexp.MustCompile(`(?:^|[\s;&|(])(?:cat|sed|head|tail|less|wc|jq)\s`)},
}

var (
	testFailure = regexp.MustCompile(`(?i)\bFAIL\b|\d+ (?:failures?|failed)|\bfailed\b|Error:|Traceback|panic:`)
	exitCode    = regexp.MustCompile(`(?:Exit code|exited with code|"exit_code":)\s*(-?\d+)`)
)

func classifyCommand(command string) []string {
	var classes []string
	for _, class := range commandClasses {
		if class.pattern.MatchString(command) {
			classes = append(classes, class.name)
		}
	}
	if len(classes) == 0 {
		return []string{"other"}
	}
	return classes
}

// fileSignals is a file's surfaces and its extension: what the request-type
// model may learn from without keeping the path.
func fileSignals(name, cwd string) []string {
	found := pathSurfacesFor([]string{name}, cwd)
	if ext := strings.ToLower(filepath.Ext(name)); ext != "" && len(ext) <= 8 {
		found = append(found, ext)
	}
	return found
}

// turnSignals reads the transcript tail for the signals of the prompt being
// submitted: the earlier prompts, and the tool calls since the last one.
//
//nolint:gocyclo // Both host transcript formats are read in one bounded pass.
func turnSignals(data []byte, session, prompt, cwd string, now time.Time) promptSignals {
	type event struct {
		prompt   string
		at       time.Time
		commands []string
		reads    []string
		edits    []string
		failed   bool
		testRun  string
	}
	var events []event
	calls := map[string]int{}
	result := func(id string, failed bool, output string) {
		i, ok := calls[id]
		if !ok {
			return
		}
		events[i].failed = failed
		if events[i].testRun != "" && (failed || testFailure.MatchString(output)) {
			events[i].testRun = "failed"
		}
	}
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
		at, _ := time.Parse(time.RFC3339, textField(entry["timestamp"]))
		switch entry["type"] {
		case "user", "assistant":
			message := record(entry["message"])
			blocks, _ := message["content"].([]any)
			if text, ok := message["content"].(string); ok {
				blocks = []any{map[string]any{"type": "text", "text": text}}
			}
			for _, raw := range blocks {
				block := record(raw)
				switch textField(block["type"]) {
				case "text":
					if entry["type"] != "user" {
						continue
					}
					if text := userAuthoredText(textField(block["text"])); text != "" && !harnessMessage.MatchString(text) {
						events = append(events, event{prompt: text, at: at})
					}
				case "tool_use":
					input := record(block["input"])
					e := event{at: at}
					switch textField(block["name"]) {
					case "Read", "NotebookRead", "Grep", "Glob":
						e.reads = fileSignals(cmp.Or(textField(input["file_path"]), textField(input["path"]), textField(input["pattern"])), cwd)
					case "Edit", "Write", "MultiEdit":
						e.edits = fileSignals(textField(input["file_path"]), cwd)
					case "Bash":
						e.commands = classifyCommand(textField(input["command"]))
						if slices.Contains(e.commands, "test") {
							e.testRun = "ran"
						}
					default:
						continue
					}
					calls[textField(block["id"])] = len(events)
					events = append(events, e)
				case "tool_result":
					output := textField(block["content"])
					if parts, ok := block["content"].([]any); ok {
						texts := []string{}
						for _, part := range parts {
							texts = append(texts, textField(record(part)["text"]))
						}
						output = strings.Join(texts, "\n")
					}
					result(textField(block["tool_use_id"]), block["is_error"] == true, output)
				}
			}
		case "response_item":
			payload := record(entry["payload"])
			switch textField(payload["type"]) {
			case "message":
				if textField(payload["role"]) != "user" {
					continue
				}
				blocks, _ := payload["content"].([]any)
				for _, raw := range blocks {
					if text := userAuthoredText(textField(record(raw)["text"])); text != "" && !harnessMessage.MatchString(text) {
						events = append(events, event{prompt: text, at: at})
					}
				}
			case "function_call", "custom_tool_call":
				arguments := map[string]any{}
				if raw := textField(payload["arguments"]); raw != "" {
					_ = json.Unmarshal([]byte(raw), &arguments)
				}
				e := event{at: at}
				switch textField(payload["name"]) {
				case "exec_command", "exec", "shell":
					command := textField(arguments["cmd"])
					if command == "" {
						if parts, ok := arguments["command"].([]any); ok {
							words := []string{}
							for _, part := range parts {
								words = append(words, textField(part))
							}
							command = strings.Join(words, " ")
						} else {
							command = textField(arguments["command"])
						}
					}
					e.commands = classifyCommand(command)
					if slices.Contains(e.commands, "test") {
						e.testRun = "ran"
					}
				case "apply_patch":
					patch := cmp.Or(textField(arguments["input"]), textField(payload["input"]))
					for _, name := range editedPaths("apply_patch", map[string]any{"input": patch}) {
						e.edits = append(e.edits, fileSignals(name, cwd)...)
					}
				default:
					continue
				}
				calls[textField(payload["call_id"])] = len(events)
				events = append(events, e)
			case "function_call_output", "custom_tool_call_output":
				output := textField(payload["output"])
				code := exitCode.FindStringSubmatch(output)
				result(textField(payload["call_id"]), code != nil && code[1] != "0", output)
			}
		}
	}
	// The prompt being submitted may already be the transcript's last entry.
	for len(events) > 0 && events[len(events)-1].prompt != "" && normalize(events[len(events)-1].prompt) == normalize(prompt) {
		events = events[:len(events)-1]
	}
	var signals promptSignals
	lastPrompt := -1
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].prompt == "" {
			continue
		}
		if lastPrompt < 0 {
			lastPrompt = i
			if !events[i].at.IsZero() {
				gap := int(now.Sub(events[i].at).Seconds())
				signals.GapSeconds = &gap
			}
		}
		if filtered := sanitize(events[i].prompt); filtered.Accepted && filtered.Excerpt != "" {
			signals.PreviousPrompts = append(signals.PreviousPrompts, filtered.Excerpt)
		}
		if len(signals.PreviousPrompts) == 2 {
			break
		}
	}
	for _, e := range events[lastPrompt+1:] {
		signals.Commands = append(signals.Commands, e.commands...)
		signals.Reads = append(signals.Reads, e.reads...)
		signals.Edits = append(signals.Edits, e.edits...)
		if e.failed {
			signals.Errors++
		}
		signals.TestFailed = signals.TestFailed || e.testRun == "failed"
	}
	signals.Reads, signals.Edits = sortedUnique(signals.Reads), sortedUnique(signals.Edits)
	return signals
}
