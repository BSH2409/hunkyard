package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	integrationassets "github.com/BSH2409/hunkyard/integrations"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// codexToolsPlugin is the name in integrations/codex-tools.
const codexToolsPlugin = "hunkyard-tools@hunkyard-local"

const codexReplyTimeout = 10 * time.Second

const codexToolsNeedApproval = "Codex runs the hooks once you trust them: start Codex, or open /hooks in it, and trust hunkyard-tools"

type codexPluginState int

const (
	codexPluginMissing codexPluginState = iota
	codexPluginNeedsApproval
	codexPluginWorking
)

func codexMarketplaceDir(home string) string {
	return filepath.Join(home, ".hunkyard", "codex-plugins")
}

func switchCodexTool(home, id string, on bool) error {
	tool := tools.Find(id)
	if !tool.IsOptionalInCodex {
		return fmt.Errorf("%s has no switch in Codex", tool.Name)
	}
	if on && !tool.IsInPreferenceHooks {
		if err := installCodexTools(home); err != nil {
			return err
		}
	}
	return tools.Switch(tools.File(home), tools.Codex, id, on)
}

// hasCodexToolOn is about the tools of the plugin.
func hasCodexToolOn(switches tools.Switches) bool {
	return slices.ContainsFunc(tools.Catalog, func(tool tools.Tool) bool {
		return tool.IsOptionalInCodex && !tool.IsInPreferenceHooks && switches.IsOn(tools.Codex, tool.ID)
	})
}

func installCodexTools(home string) error {
	state, err := readCodexPluginState(home)
	if err != nil || state != codexPluginMissing {
		return err
	}
	if _, err := exec.LookPath("hunkyard"); err != nil {
		return errors.New("the hunkyard command is not on PATH, where Codex's hooks look for it")
	}
	if err := writeCodexTools(home); err != nil {
		return err
	}
	if err := runCodexPlugin("marketplace", "add", codexMarketplaceDir(home)); err != nil {
		return err
	}
	if err := runCodexPlugin("add", codexToolsPlugin); err != nil {
		return err
	}
	if state, err = readCodexPluginState(home); err == nil && state == codexPluginMissing {
		err = fmt.Errorf("codex installed %s but does not list its hooks", codexToolsPlugin)
	}
	return err
}

// refreshCodexTools copies the plugin's files into Codex again where it is
// installed. Codex keeps its trust when they are the same.
func refreshCodexTools(home string, out io.Writer) error {
	if _, err := os.Stat(codexMarketplaceDir(home)); err != nil {
		return nil //nolint:nilerr // no Codex tool was ever switched on
	}
	if err := writeCodexTools(home); err != nil {
		return err
	}
	if _, err := exec.LookPath("codex"); err != nil {
		return nil //nolint:nilerr // hunkyard tools reports a missing codex
	}
	state, err := readCodexPluginState(home)
	if err != nil || state == codexPluginMissing {
		return err
	}
	if err := runCodexPlugin("add", codexToolsPlugin); err != nil {
		return err
	}
	if state, err = readCodexPluginState(home); err == nil && state == codexPluginNeedsApproval {
		fmt.Fprintln(out, codexToolsNeedApproval)
	}
	return err
}

func writeCodexTools(home string) error {
	files, err := integrationassets.CodexTools()
	if err != nil {
		return err
	}
	for name, data := range files {
		if err := config.AtomicWriteFile(filepath.Join(codexMarketplaceDir(home), filepath.FromSlash(name)), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func runCodexPlugin(args ...string) error {
	if output, err := exec.Command("codex", append([]string{"plugin"}, args...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("codex plugin %s failed: %w: %s", args[0], err, strings.TrimSpace(string(output)))
	}
	return nil
}

// readCodexPluginState asks Codex itself: only it can tell whether the user's
// trust still matches the plugin's files.
func readCodexPluginState(home string) (codexPluginState, error) {
	if _, err := exec.LookPath("codex"); err != nil {
		return codexPluginMissing, errors.New("the codex command is not on PATH")
	}
	var listed struct {
		Data []struct {
			Hooks []struct {
				PluginID    string `json:"pluginId"`
				Enabled     bool   `json:"enabled"`
				TrustStatus string `json:"trustStatus"`
			} `json:"hooks"`
		} `json:"data"`
	}
	if err := askCodex("hooks/list", map[string]any{"cwds": []string{home}}, &listed); err != nil {
		return codexPluginMissing, fmt.Errorf("codex did not list its hooks: %w", err)
	}
	state := codexPluginMissing
	for _, folder := range listed.Data {
		for _, hook := range folder.Hooks {
			switch {
			case hook.PluginID != codexToolsPlugin:
			case !hook.Enabled || hook.TrustStatus != "trusted":
				return codexPluginNeedsApproval, nil
			default:
				state = codexPluginWorking
			}
		}
	}
	return state, nil
}

// askCodex sends one request to a codex app-server of its own.
func askCodex(method string, params, result any) error {
	ctx, cancel := context.WithTimeout(context.Background(), codexReplyTimeout)
	defer cancel()
	server := exec.CommandContext(ctx, "codex", "app-server")
	server.WaitDelay = time.Second
	requests, err := server.StdinPipe()
	if err != nil {
		return err
	}
	replies, err := server.StdoutPipe()
	if err != nil {
		return err
	}
	if err := server.Start(); err != nil {
		return err
	}
	// The end of its input stops the server.
	defer func() { _ = requests.Close(); _, _ = io.Copy(io.Discard, replies); _ = server.Wait() }()
	const initializeID, requestID = 1, 2
	encoder := json.NewEncoder(requests)
	for _, message := range []map[string]any{
		{"id": initializeID, "method": "initialize", "params": map[string]any{"clientInfo": map[string]any{"name": "hunkyard", "version": "1"}}},
		{"method": "initialized"},
		{"id": requestID, "method": method, "params": params},
	} {
		if err := encoder.Encode(message); err != nil {
			return err
		}
	}
	lines := bufio.NewReader(replies)
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			return errors.Join(err, ctx.Err())
		}
		var reply struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(line, &reply); err != nil {
			return err
		}
		switch {
		case reply.Error != nil:
			return errors.New(reply.Error.Message)
		case reply.ID == requestID:
			return json.Unmarshal(reply.Result, result)
		}
	}
}
