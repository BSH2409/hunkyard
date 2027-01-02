package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/reviewrequests"
	"github.com/BSH2409/hunkyard/internal/statusline"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/toolstui"
	"github.com/BSH2409/hunkyard/internal/turntests"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

type toolsSetup struct{ home string }

func (h toolsSetup) Switch(host tools.Host, id string, on bool) error {
	tool := tools.Find(id)
	if tool.IsScheduledJob {
		return switchReviewRequests(h.home, on)
	}
	if on && tool.IsInPreferenceHooks {
		if state := preferenceHookState(host); state.State != toolstui.On {
			return errors.New(state.Detail)
		}
	}
	if host == tools.Codex {
		return switchCodexTool(h.home, id, on)
	}
	return switchClaudeTool(h.home, id, on)
}

func (h toolsSetup) SetOption(key, text string) error {
	switch {
	case key == tools.TestCommand:
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		return turntests.SetCommand(h.home, cwd, strings.TrimSpace(text))
	case key == tools.NotifyWebhook && text != "":
		return connectWebhook(h.home, text)
	case key == tools.NotifyWebhook:
		return tools.SetWebhook(tools.File(h.home), "")
	case key == tools.ReviewAgent || key == tools.ReviewModel || key == tools.ReviewHelperModel:
		return h.setReviewer(key, text)
	}
	return tools.SetOption(tools.File(h.home), key, text)
}

func (h toolsSetup) CommandText(command string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return statusline.CommandText(context.Background(), command, cwd)
}

// setReviewer keeps the models fitting the agent: each has its own, and a default
// is not stored, so that a later Hunkyard can choose a better one.
func (h toolsSetup) setReviewer(key, text string) error {
	path := tools.File(h.home)
	switches, err := tools.Read(path)
	if err != nil {
		return err
	}
	host := switches.Option(tools.ReviewAgent)
	if key != tools.ReviewAgent && strings.TrimSpace(text) == defaultReviewModel(key, switches) {
		text = ""
	}
	if err := tools.SetOption(path, key, text); err != nil || key != tools.ReviewAgent {
		return err
	}
	if switches, err = tools.Read(path); err != nil || switches.Option(tools.ReviewAgent) == host {
		return err
	}
	return errors.Join(tools.SetOption(path, tools.ReviewModel, ""), tools.SetOption(path, tools.ReviewHelperModel, ""))
}

func defaultReviewModel(key string, switches tools.Switches) string {
	host := switches.Option(tools.ReviewAgent)
	if key == tools.ReviewHelperModel {
		return reviewrequests.DefaultHelperModel(host, reviewrequests.ReviewModel(switches))
	}
	return reviewrequests.DefaultModel(host)
}

func (h toolsSetup) Choices(key string) ([]tools.Choice, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if key == tools.ReviewAccounts {
		return reviewrequests.AccountChoices(ctx)
	}
	switches, err := tools.Read(tools.File(h.home))
	if err != nil {
		return nil, err
	}
	if key == tools.ReviewModel || key == tools.ReviewHelperModel {
		return reviewrequests.ModelChoices(switches.Option(tools.ReviewAgent), defaultReviewModel(key, switches)), nil
	}
	return reviewrequests.RepositoryChoices(ctx, switches.List(tools.ReviewAccounts))
}

func (h toolsSetup) options(tool tools.Tool, switches tools.Switches) []toolstui.OptionValue {
	var values []toolstui.OptionValue
	for _, option := range tool.Options {
		value := toolstui.OptionValue{Option: option, Value: switches.Option(option.Key), IsSet: switches.IsOptionSet(option.Key)}
		switch option.Key {
		case tools.TestCommand:
			// Outside a repository there is none.
			cwd, _ := os.Getwd()
			value.Value, _ = turntests.Command(h.home, cwd)
			value.IsSet = value.Value != ""
		case tools.ReviewModel, tools.ReviewHelperModel:
			value.WhenEmpty = defaultReviewModel(option.Key, switches) + " (default)"
		case tools.NotifyWebhook:
			value.IsSet = switches.Webhook != ""
			if value.IsSet {
				value.Value = webhook.Host(switches.Webhook)
			}
		}
		values = append(values, value)
	}
	return values
}

// howToSetUp says it for where the option cannot be edited in place.
var howToSetUp = map[string]string{
	tools.TestCommand:   "Set the command in each repository: hunkyard tools tests 'COMMAND'",
	tools.NotifyWebhook: "Set where the messages go: hunkyard tools notify URL",
}

func (h toolsSetup) Tools() ([]toolstui.Row, error) {
	switches, err := tools.Read(tools.File(h.home))
	codexStates := codexToolStates(h.home, switches)
	_, claudeErr := exec.LookPath("claude")
	isPluginEnabled := pluginIsEnabled(claudeProfileInUse(), claudeToolsPlugin)
	var rows []toolstui.Row
	for _, tool := range tools.Catalog {
		row := toolstui.Row{ID: tool.ID, Name: tool.Name, IsOptional: tool.IsOptional, IsOptionalInCodex: tool.IsOptionalInCodex,
			Claude: claudeToolState(tool, switches, isPluginEnabled), Codex: codexStates[tool.ID],
			Summary: tool.Summary, RunsAlone: tool.IsScheduledJob, Options: h.options(tool, switches)}
		if tool.IsScheduledJob {
			row.IsOptionalInCodex, row.Codex = true, row.Claude
		} else if claudeErr != nil {
			row.Claude = toolstui.HostState{State: toolstui.NotAvailable, Detail: "The claude command is not on PATH"}
		}
		for _, option := range row.Options {
			for _, host := range []*toolstui.HostState{&row.Claude, &row.Codex} {
				if option.IsRequired && !option.IsSet && host.State == toolstui.On {
					host.NeedsSetup, host.Detail = true, howToSetUp[option.Key]
				}
			}
		}
		rows = append(rows, row)
	}
	return rows, err
}

func claudeToolState(tool tools.Tool, switches tools.Switches, isPluginEnabled bool) toolstui.HostState {
	switch {
	case tool.IsOptional && !switches.IsOn(tools.Claude, tool.ID):
		return toolstui.HostState{State: toolstui.Off}
	case tool.IsScheduledJob:
		if !reviewrequests.HasCron() {
			return toolstui.HostState{State: toolstui.Off, Detail: "The cron job is missing. Switch the tool on again"}
		}
		return toolstui.HostState{State: toolstui.On}
	case tool.IsInPreferenceHooks:
		return preferenceHookState(tools.Claude)
	case !isPluginEnabled:
		return toolstui.HostState{State: toolstui.Off, Detail: "The plugin is not enabled in this Claude Code profile. Run: hunkyard install claude-tools"}
	case !tool.IsOptional:
		return toolstui.HostState{State: toolstui.AlwaysOn}
	}
	return toolstui.HostState{State: toolstui.On}
}

// preferenceHookState is the state of a tool that is switched on and runs in
// the preference hooks.
func preferenceHookState(host tools.Host) toolstui.HostState {
	if file, err := preferences.HookFile(string(host)); err == nil {
		hooks, _ := os.ReadFile(file)
		if strings.Contains(string(hooks), " preferences hook --event UserPromptSubmit ") {
			return toolstui.HostState{State: toolstui.On}
		}
	}
	return toolstui.HostState{State: toolstui.Off, Detail: fmt.Sprintf("Hunkyard's hooks are missing in %s. Run: hunkyard preferences install-hook --host %s", host.Name(), host)}
}

// codexToolStates starts Codex only when a tool of the plugin is on there.
func codexToolStates(home string, switches tools.Switches) map[string]toolstui.HostState {
	whenOn, whenOff := toolstui.HostState{State: toolstui.On}, toolstui.HostState{State: toolstui.Off}
	if _, err := exec.LookPath("codex"); err != nil {
		whenOn = toolstui.HostState{State: toolstui.NotAvailable, Detail: "The codex command is not on PATH"}
		whenOff = whenOn
	} else if hasCodexToolOn(switches) {
		switch state, err := readCodexPluginState(home); {
		case err != nil:
			whenOn = toolstui.HostState{State: toolstui.Off, Detail: capitalized(err.Error())}
		case state == codexPluginMissing:
			whenOn = toolstui.HostState{State: toolstui.Off, Detail: "The plugin is not enabled in Codex. Switch the tool on again to install it"}
		case state == codexPluginNeedsApproval:
			whenOn = toolstui.HostState{State: toolstui.NeedsApproval, Detail: codexToolsNeedApproval}
		}
	}
	states := map[string]toolstui.HostState{}
	for _, tool := range tools.Catalog {
		switch isOn := switches.IsOn(tools.Codex, tool.ID); {
		case tool.IsInPreferenceHooks && isOn && whenOff.State == toolstui.Off:
			states[tool.ID] = preferenceHookState(tools.Codex)
		case tool.IsOptionalInCodex && isOn:
			states[tool.ID] = whenOn
		case tool.IsOptionalInCodex:
			states[tool.ID] = whenOff
		case tool.CodexAlternative != "":
			states[tool.ID] = toolstui.HostState{State: toolstui.BuiltIn, Detail: tool.CodexAlternative}
		default:
			states[tool.ID] = toolstui.HostState{State: toolstui.NotAvailable}
		}
	}
	return states
}
