package preferences

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

//go:embed assets/maintenance-instructions.md
var maintenanceInstructions string

const maintenanceTimeout = 15 * time.Minute

// maintenanceRunner runs the configured model CLI with the prompt on stdin.
type maintenanceRunner func(ctx context.Context, argv, env []string, dir string, stdin []byte) ([]byte, error)

// maintenanceRun is the outcome of the last automatic maintenance attempt.
type maintenanceRun struct {
	At         string `json:"at"`
	Host       string `json:"host"`
	Model      string `json:"model"`
	Effort     string `json:"effort"`
	Outcome    string `json:"outcome"`
	ErrorClass string `json:"error_class,omitempty"`
}

var authFailure = regexp.MustCompile(`(?i)\b401\b|unauthori[sz]ed|not logged in|please (?:run )?log ?in|login required|failed to authenticate|sign in again|log ?in again`)

func maintenanceArgv(p config.PreferencesMaintenance) []string {
	if p.Host == "codex" {
		return []string{"codex", "exec", "-m", p.Model, "-c", fmt.Sprintf("model_reasoning_effort=%q", p.Effort), "-s", "read-only", "--skip-git-repo-check", "-"}
	}
	return []string{"claude", "-p", "--model", p.Model, "--effort", p.Effort, "--output-format", "text"}
}

// maintenanceChildEnv strips the launching host session's identity, so a
// nested claude or codex run starts as a fresh, independent session, while
// keeping the configuration directories it needs to authenticate.
func maintenanceChildEnv(environ []string) []string {
	env := []string{}
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		hostSession := name == "CLAUDECODE" || strings.HasPrefix(name, "CLAUDE_CODE_") || strings.HasPrefix(name, "CODEX_") && name != "CODEX_HOME"
		if !hostSession && name != "LEARN_PREFERENCES_MAINTENANCE" {
			env = append(env, entry)
		}
	}
	return append(env, "LEARN_PREFERENCES_MAINTENANCE=1")
}

func execMaintenanceRunner(ctx context.Context, argv, env []string, dir string, stdin []byte) ([]byte, error) {
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	command.Env = env
	command.Dir = dir
	command.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		return out, fmt.Errorf("%w: %s %s", err, strings.TrimSpace(stderr.String()), strings.TrimSpace(string(out)))
	}
	return out, nil
}

// extractProposalJSON takes the single JSON object a model returned, even
// when it is wrapped in Markdown fences or prose.
func extractProposalJSON(output []byte) ([]byte, error) {
	start, end := bytes.IndexByte(output, '{'), bytes.LastIndexByte(output, '}')
	if start < 0 || end < start {
		return nil, fmt.Errorf("no JSON object in output")
	}
	candidate := output[start : end+1]
	var object map[string]any
	if err := json.Unmarshal(candidate, &object); err != nil {
		return nil, err
	}
	return candidate, nil
}

func maintenancePrompt(dry map[string]any, rejection string) ([]byte, error) {
	input, err := json.Marshal(map[string]any{"input_digest": dry["input_digest"], "batch": dry["batch"]})
	if err != nil {
		return nil, err
	}
	var prompt strings.Builder
	prompt.WriteString(maintenanceInstructions)
	prompt.WriteString("\n" + ruleWritingConvention())
	prompt.WriteString("\n## Proposal JSON schema\n\n")
	prompt.Write(proposalSchema)
	prompt.WriteString("\n\n## Maintenance input\n\n")
	prompt.Write(input)
	if rejection != "" {
		prompt.WriteString("\n\nYour previous proposal was rejected by the validator: " + rejection + "\nCorrect it.")
	}
	prompt.WriteString("\n\nReturn only the proposal JSON object.\n")
	return []byte(prompt.String()), nil
}

func (s *Store) lastMaintenanceRun() maintenanceRun {
	var run maintenanceRun
	data, err := regularFile(s.dataPath("maintenance-run.json"))
	if err != nil || json.Unmarshal(data, &run) != nil {
		return maintenanceRun{}
	}
	return run
}

func (s *Store) recordMaintenanceRun(p config.PreferencesMaintenance, start time.Time, outcome, errorClass string, counts map[string]int) {
	run := maintenanceRun{At: s.config.Clock().UTC().Format(time.RFC3339), Host: p.Host, Model: p.Model, Effort: p.Effort, Outcome: outcome, ErrorClass: errorClass}
	if encoded, err := json.Marshal(run); err == nil && ensureDirectory(s.dataPath()) == nil {
		_ = atomicReplace(s.dataPath("maintenance-run.json"), append(encoded, '\n'))
	}
	kind, detail := activityMaintenanceSucceeded, p.Host+" "+p.Model
	if outcome != "success" {
		kind, detail = activityMaintenanceFailed, errorClass
	}
	_ = s.recordActivity(ActivityEvent{Kind: kind, Detail: detail})
	s.recordMaintenance(JobMaintenance, start, outcome, errorClass, counts)
}

// runAutomaticMaintenance consolidates pending observations with the
// configured model CLI. The engine still validates every proposal; a
// rejected proposal is retried once with the validation error.
//
//nolint:gocyclo // Each failure class maps to one recorded outcome in a single locked run.
func (s *Store) runAutomaticMaintenance(ctx context.Context, p config.PreferencesMaintenance, force bool, run maintenanceRunner) (map[string]any, error) {
	start := time.Now()
	p = p.Resolved()
	if p.Host == "" {
		return map[string]any{"status": "disabled"}, nil
	}
	if !p.Supported() {
		s.recordMaintenanceRun(p, start, "failed", "invalid_config", nil)
		return map[string]any{"status": "failed", "error_class": "invalid_config"}, nil
	}
	if !force && readJSONFile(s.dataPath("state.json"))["last_success_local_date"] == s.config.Clock().Local().Format("2006-01-02") {
		return map[string]any{"status": "already_complete"}, nil
	}
	var result map[string]any
	err := s.withAutoLock(JobMaintenance, func() error {
		dry, err := s.maintain("dry_run", nil)
		if err != nil {
			return err
		}
		observations := 0
		switch values := record(dry["batch"])["observations"].(type) {
		case []any:
			observations = len(values)
		case []map[string]any:
			observations = len(values)
		}
		if dry["status"] != "needs_proposal" || observations == 0 {
			result = map[string]any{"status": "no_work"}
			return nil
		}
		if !networkUp() {
			result = map[string]any{"status": "skipped", "reason": errorOffline}
			return nil
		}
		fail := func(class string) {
			s.recordMaintenanceRun(p, start, "failed", class, nil)
			result = map[string]any{"status": "failed", "error_class": class}
		}
		rejection := ""
		for attempt := 0; attempt < 2; attempt++ {
			prompt, err := maintenancePrompt(dry, rejection)
			if err != nil {
				return err
			}
			runCtx, cancel := context.WithTimeout(ctx, maintenanceTimeout)
			output, err := run(runCtx, maintenanceArgv(p), maintenanceChildEnv(os.Environ()), s.config.Root, prompt)
			timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)
			cancel()
			switch {
			case err != nil && !timedOut && (authFailure.MatchString(err.Error()) || authFailure.Match(output)):
				fail("auth_failed")
				return nil //nolint:nilerr // The failure is recorded as a maintenance outcome, not returned.
			case (timedOut || err != nil) && sleptSince(start):
				fail(errorSuspended)
				return nil
			case timedOut:
				fail("timeout")
				return nil
			case err != nil && (offlineFailure.MatchString(err.Error()) || offlineFailure.Match(output)):
				fail(errorOffline)
				return nil //nolint:nilerr // The failure is recorded as a maintenance outcome, not returned.
			case err != nil:
				fail("command_failed")
				return nil //nolint:nilerr // The failure is recorded as a maintenance outcome, not returned.
			}
			proposal, err := extractProposalJSON(output)
			if err != nil {
				fail("invalid_output")
				return nil //nolint:nilerr // The failure is recorded as a maintenance outcome, not returned.
			}
			mode := "due"
			if force {
				mode = "force"
			}
			applied, err := s.maintain(mode, proposal)
			if err == nil {
				s.recordMaintenanceRun(p, start, "success", "", proposalCounts(proposal))
				result = applied
				return nil
			}
			rejection = err.Error()
			if errors.Is(err, errStaleProposal) {
				// Observations arrived while the model ran: the retry gets the
				// current batch, not a second copy of the stale one.
				if dry, err = s.maintain("dry_run", nil); err != nil {
					return err
				}
				rejection = ""
			}
		}
		fail("rejected")
		return nil
	})
	if lockBusy(err) {
		return map[string]any{"status": "already_running"}, nil
	}
	return result, err
}

// startDetached launches a background process that outlives the hook.
var startDetached = func(argv []string, logPath string) error {
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	command := exec.Command(argv[0], argv[1:]...)
	command.Stdout, command.Stderr = log, log
	command.Env = maintenanceChildEnv(os.Environ())
	command.Dir = filepath.Dir(logPath)
	detachProcess(command)
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}

// startMaintenanceIfDue starts automatic maintenance in the background when
// a model host is configured and unprocessed observations are waiting and
// today's maintenance has not succeeded, or auto polish is due.
func (s *Store) startMaintenanceIfDue(current *generation, maintenance config.PreferencesMaintenance) {
	if maintenance.Host == "" {
		return
	}
	state := readJSONFile(s.dataPath("state.json"))
	maintenanceDue := s.unprocessedCount(current) > 0 && state["last_success_local_date"] != s.config.Clock().Local().Format("2006-01-02")
	if !maintenanceDue && !s.autoPolishDue(maintenance) {
		return
	}
	_, _ = s.startAutoMaintenance("--trigger", "session_start")
}
