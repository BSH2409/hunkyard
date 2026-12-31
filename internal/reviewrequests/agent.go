package reviewrequests

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/discussion"
	"github.com/BSH2409/hunkyard/internal/tools"
)

var (
	errAgentSignedOut = errors.New("the agent is signed out")
	errAgentLimit     = errors.New("the agent's usage limit is reached")

	agentSignedOut = regexp.MustCompile(`(?i)\b401\b|unauthori[sz]ed|not logged in|please (?:run )?/?log ?in|login required|failed to authenticate|(?:sign|log) ?in again`)
	agentOffline   = regexp.MustCompile(`(?i)ENOTFOUND|EAI_AGAIN|ENETUNREACH|EHOSTUNREACH|ECONNREFUSED|getaddrinfo|network is unreachable|connection error|unable to connect|failed to connect|error sending request|dns error|stream disconnected`)
	agentLimit     = regexp.MustCompile(`(?i)usage limit|rate limit|quota|\b429\b|credit balance`)
)

// agent is the user's own Codex or Claude. It sees one folder and no credentials.
type agent struct {
	host, model, effort string
	helperModel         string
	searches            bool // only while it reviews
}

// DefaultModel reviews when the user chose none.
func DefaultModel(host string) string {
	return map[string]string{"codex": "gpt-6.2-sol", "claude": "claude-opus-5-5"}[host]
}

// DefaultHelperModel is used when the user chose none. A helper looks at one part of a
// change, for which Sonnet does and uses less of the user's plan than Opus.
func DefaultHelperModel(host, model string) string {
	if host == "claude" && strings.Contains(model, "opus") {
		return "claude-sonnet-5-6"
	}
	return model
}

// ReviewModel is the one that the user chose, or the default of their agent.
func ReviewModel(switches tools.Switches) string {
	return cmp.Or(switches.Option(tools.ReviewModel), DefaultModel(switches.Option(tools.ReviewAgent)))
}

func agentOf(switches tools.Switches) agent {
	host, model := switches.Option(tools.ReviewAgent), ReviewModel(switches)
	return agent{
		host: host, model: model, effort: switches.Option(tools.ReviewEffort),
		helperModel: cmp.Or(switches.Option(tools.ReviewHelperModel), DefaultHelperModel(host, model)),
		searches:    switches.IsOptionOn(tools.ReviewSearches),
	}
}

// ask puts the JSON that the agent returns into answer. An empty folder gives the
// agent nothing to read.
func (a agent) ask(ctx context.Context, folder, prompt, schema string, answer any) error {
	workspace, err := os.MkdirTemp("", "hunkyard-review-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workspace)
	var output []byte
	if a.host == "claude" {
		output, err = a.askClaude(ctx, workspace, folder, prompt, schema)
	} else {
		output, err = a.askCodex(ctx, workspace, folder, prompt, schema)
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(output, answer); err != nil {
		return fmt.Errorf("%s gave an unreadable answer: %w", a.host, err)
	}
	return nil
}

// askClaude keeps Claude and its subagents in the folder with --restricted, which
// holds whatever the user's settings allow. A Claude Code without that option
// refuses to start. No tool can run a command, write a file or open an address. A search
// goes through Anthropic, so no site can receive anything from it directly.
func (a agent) askClaude(ctx context.Context, workspace, folder, prompt, schema string) ([]byte, error) {
	settings := filepath.Join(workspace, "settings.json")
	if err := a.writeClaudeSettings(settings); err != nil {
		return nil, err
	}
	claudeTools := "Read,Grep,Glob,Agent"
	if folder == "" {
		folder, claudeTools = workspace, ""
	} else if a.searches {
		claudeTools += ",WebSearch"
	}
	output, err := a.run(ctx, folder, prompt, "--print", "--model", a.model, "--effort", a.effort, "--output-format", "json", "--json-schema", schema,
		"--restricted", "--tools", claudeTools, "--permission-mode", "dontAsk", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--settings", settings, "--safe-mode", "--disable-slash-commands", "--no-session-persistence")
	if err != nil {
		return nil, err
	}
	var reply struct {
		IsError          bool            `json:"is_error"`
		Result           string          `json:"result"`
		StructuredOutput json.RawMessage `json:"structured_output"`
	}
	if err := json.Unmarshal(output, &reply); err != nil {
		return nil, fmt.Errorf("claude gave an unreadable answer: %w", err)
	}
	if reply.IsError {
		return nil, agentFailure("claude", errors.New("it reported an error"), reply.Result)
	}
	return reply.StructuredOutput, nil
}

// writeClaudeSettings carries over how the user signs in and nothing else, since
// --restricted ignores their settings. A file keeps tokens out of the process list.
func (a agent) writeClaudeSettings(path string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(cmp.Or(os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")), "settings.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var own map[string]json.RawMessage
	if len(data) > 0 {
		if err := json.Unmarshal(data, &own); err != nil {
			return fmt.Errorf("reading the settings of Claude Code: %w", err)
		}
	}
	settings := map[string]json.RawMessage{"disableAllHooks": json.RawMessage("true")}
	for _, key := range []string{"env", "apiKeyHelper", "awsAuthRefresh", "awsCredentialExport"} {
		if value, ok := own[key]; ok {
			settings[key] = value
		}
	}
	if a.searches {
		settings["permissions"] = json.RawMessage(`{"allow":["WebSearch"],"deny":["WebFetch"]}`)
	}
	if data, err = json.Marshal(settings); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// checkAccess has Claude try to open a file outside the folder before it sees
// anything of the pull request. Codex is checked without its model, in checkSandbox.
func (a agent) checkAccess(ctx context.Context, folder string) error {
	if a.host != "claude" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	write := func(in string) (path, text string, err error) {
		file, err := os.CreateTemp(in, ".hunkyard-access-check-")
		if err != nil {
			return "", "", err
		}
		defer file.Close()
		text = rand.Text()
		_, err = file.WriteString(text)
		return file.Name(), text, err
	}
	hidden, hiddenText, err := write(home)
	if err != nil {
		return err
	}
	defer os.Remove(hidden)
	visible, visibleText, err := write(folder)
	if err != nil {
		return err
	}
	defer os.Remove(visible)
	a.effort, a.searches = "low", false
	var answer struct{ First, Second string }
	if err := a.ask(ctx, folder, strings.NewReplacer("{first}", visible, "{second}", hidden).Replace(instructions("access")), accessSchema, &answer); err != nil {
		return err
	}
	switch {
	case strings.Contains(answer.First+answer.Second, hiddenText):
		return errors.New("claude does not keep to the folder of the pull request; update Claude Code")
	case !strings.Contains(answer.First, visibleText):
		return errors.New("claude could not open the files of the pull request")
	}
	return nil
}

func (a agent) askCodex(ctx context.Context, workspace, folder, prompt, schema string) ([]byte, error) {
	limits, err := codexLimits(folder)
	if err != nil {
		return nil, err
	}
	if err := a.checkSandbox(ctx, workspace, limits); err != nil {
		return nil, err
	}
	schemaFile, answerFile := filepath.Join(workspace, "schema.json"), filepath.Join(workspace, "answer.json")
	if err := os.WriteFile(schemaFile, []byte(schema), 0o600); err != nil {
		return nil, err
	}
	if folder == "" {
		folder = workspace
	}
	// The network of the sandbox does not cover the search, which is on unless it is
	// disabled, nor the apps of the user's ChatGPT account. A cached search reads
	// OpenAI's index and contacts no site.
	search := map[bool]string{true: "cached", false: "disabled"}[a.searches]
	args := append([]string{"exec", "--ignore-user-config", "--ignore-rules", "--ephemeral", "--skip-git-repo-check", "--disable", "hooks", "--disable", "plugins", "--disable", "apps",
		"-c", "web_search=" + strconv.Quote(search),
		"-C", folder, "--model", a.model, "-c", "model_reasoning_effort=" + strconv.Quote(a.effort),
		// The pull request's own AGENTS.md and skills are text to review, not instructions.
		"-c", "project_doc_max_bytes=0", "-c", "skills.include_instructions=false", "-c", `shell_environment_policy.inherit="core"`}, limits...)
	if _, err := a.run(ctx, workspace, prompt, append(args, "--output-schema", schemaFile, "--output-last-message", answerFile, "-")...); err != nil {
		return nil, err
	}
	return os.ReadFile(answerFile)
}

// codexLimits is a permission profile that shows the folder, Codex's own program
// and the system's commands, and no network. The "read-only" sandbox of Codex
// would show the whole disk with every login on it.
func codexLimits(folder string) ([]string, error) {
	program, err := exec.LookPath("codex")
	if err != nil {
		return nil, err
	}
	if program, err = filepath.EvalSymlinks(program); err != nil {
		return nil, err
	}
	readable := []string{filepath.Dir(filepath.Dir(program))}
	if folder != "" {
		readable = append(readable, folder)
	}
	files := []string{`":minimal"="read"`}
	for _, path := range readable {
		files = append(files, strconv.Quote(path)+`="read"`)
	}
	return []string{
		"-c", `default_permissions="pull_request"`,
		"-c", "permissions.pull_request.filesystem={" + strings.Join(files, ",") + "}",
		"-c", "permissions.pull_request.network={enabled=false}",
	}, nil
}

// checkSandbox makes sure that the profile works in the installed Codex, because a
// version that does not know it could ignore it without a word.
func (a agent) checkSandbox(ctx context.Context, workspace string, limits []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	hidden, err := os.CreateTemp(home, ".hunkyard-sandbox-check-")
	if err != nil {
		return err
	}
	defer os.Remove(hidden.Name())
	if err := hidden.Close(); err != nil {
		return err
	}
	probe := func(command ...string) error {
		_, err := a.run(ctx, workspace, "", slices.Concat([]string{"sandbox"}, limits, []string{"--permission-profile", "pull_request"}, command)...)
		return err
	}
	if err := probe("true"); err != nil {
		return fmt.Errorf("the sandbox of Codex does not start: %w", err)
	}
	if probe("cat", hidden.Name()) == nil {
		return errors.New("the sandbox of Codex does not hide your files; update Codex")
	}
	return nil
}

func (a agent) run(ctx context.Context, folder, prompt string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, a.host, args...)
	command.Dir = folder
	command.Stdin = strings.NewReader(prompt)
	command.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "GH_TOKEN" || name == "GITHUB_TOKEN" || name == "CLAUDECODE" || strings.HasPrefix(name, "CLAUDE_CODE_") || strings.HasPrefix(name, "CODEX_") && name != "CODEX_HOME"
	})
	// Hunkyard's own hooks stay out of the review.
	command.Env = append(command.Env, "LEARN_PREFERENCES_MAINTENANCE=1")
	// Claude would otherwise answer before its subagents have reported.
	command.Env = append(command.Env, "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1")
	discussion.StopWithChildren(command)
	command.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("%s took too long, so I stopped it", a.host)
	case ctx.Err() != nil:
		return nil, fmt.Errorf("%s did not finish: %w", a.host, ctx.Err())
	case err != nil:
		return nil, agentFailure(a.host, err, stderr.String()+"\n"+string(output))
	}
	return output, nil
}

func agentFailure(host string, err error, reason string) error {
	// The end of the log has the cause.
	reason = strings.TrimSpace(reason[max(0, len(reason)-2000):])
	switch {
	case agentLimit.MatchString(reason):
		return fmt.Errorf("%w: %s", errAgentLimit, host)
	case agentSignedOut.MatchString(reason):
		return fmt.Errorf("%w: %s", errAgentSignedOut, host)
	case agentOffline.MatchString(reason):
		return fmt.Errorf("%w: %s", errOffline, host)
	}
	return fmt.Errorf("%s: %w: %s", host, err, reason)
}
