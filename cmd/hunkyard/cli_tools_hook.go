package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/commandguard"
	"github.com/BSH2409/hunkyard/internal/secretguard"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/turntests"
	"github.com/BSH2409/hunkyard/internal/undo"
)

const toolsHookUsage = "Usage: hunkyard _tools-hook --host claude|codex --event EVENT\n\nAnswer one hook event for the tools that are on: run by the hunkyard-tools plugins."

// The guards come first: nothing is recorded for a call they refuse.
var toolHandlers = []struct {
	tool   string
	handle toolhooks.Handler
}{
	{tools.CommandGuard, commandguard.Handle},
	{tools.SecretGuard, secretguard.Handle},
	{tools.Undo, undo.Handle},
	{tools.TurnTests, turntests.Handle},
}

func runToolsHook(args []string) {
	parser := flag.NewFlagSet("_tools-hook", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	host, event := parser.String("host", "", ""), parser.String("event", "", "")
	if parser.Parse(args) != nil || !tools.Host(*host).IsKnown() || *event == "" {
		fmt.Fprintln(os.Stderr, toolsHookUsage)
		clicmd.ExitCode(2)
	}
	call := toolhooks.Call{Host: tools.Host(*host), Event: *event}
	home, err := os.UserHomeDir()
	if err == nil {
		err = json.NewDecoder(os.Stdin).Decode(&call)
	}
	if err == nil && call.Host == tools.Codex {
		call, err = toolhooks.FromCodex(call)
	}
	var reply toolhooks.Reply
	if err == nil {
		reply = answerToolCall(home, call, os.Stderr)
	} else {
		fmt.Fprintln(os.Stderr, err)
	}
	var output any = reply
	if call.Host == tools.Codex {
		output = reply.ForCodex(call.Event)
	}
	_ = json.NewEncoder(os.Stdout).Encode(output)
}

// answerToolCall lets the call through when a tool fails: a fault in Hunkyard must
// not stop the agent.
func answerToolCall(home string, call toolhooks.Call, stderr io.Writer) toolhooks.Reply {
	switches, err := tools.Read(tools.File(home))
	if err != nil {
		fmt.Fprintln(stderr, err)
	}
	var reply toolhooks.Reply
	for _, handler := range toolHandlers {
		if !switches.IsOn(call.Host, handler.tool) {
			continue
		}
		answer, err := handler.handle(home, call)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", handler.tool, err)
			continue
		}
		if answer.Denied != nil {
			return answer
		}
		if answer.Undo != nil {
			reply.Undo = answer.Undo
		}
		if answer.Continue != "" {
			reply.Continue = answer.Continue
		}
		if answer.Notice != "" {
			reply.Notice = answer.Notice
		}
	}
	return reply
}
