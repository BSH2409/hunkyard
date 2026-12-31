package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

const toolsNotifyUsage = `Usage: hunkyard tools notify [URL | --clear]

Set the chat webhook that hunkyard notify posts to, and switch Notify on. A test
message goes there first. Quote the URL. Without one, show which host is set, or
how to get a webhook in Google Chat. --clear removes it.

Any other webhook that accepts {"text": "…"} works too, without the layout and
the threads.`

var errToolsNotifyUsage = errors.New("unknown arguments")

func runToolsNotify(args []string) {
	home, err := os.UserHomeDir()
	if err == nil {
		err = toolsNotify(os.Stdout, home, args)
	}
	switch {
	case errors.Is(err, errToolsNotifyUsage):
		fmt.Fprintln(os.Stderr, toolsNotifyUsage)
		clicmd.ExitCode(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
}

func toolsNotify(stdout io.Writer, home string, args []string) error {
	switch {
	case len(args) == 0:
		switches, err := tools.Read(tools.File(home))
		if err != nil {
			return err
		}
		if switches.Webhook == "" {
			fmt.Fprintln(stdout, "No webhook is set. In Google Chat:")
			for i, step := range append(webhook.GoogleChatSteps, "Run: hunkyard tools notify 'URL'") {
				fmt.Fprintf(stdout, "  %d. %s\n", i+1, step)
			}
			return nil
		}
		fmt.Fprintln(stdout, "Messages go to a webhook on "+webhook.Host(switches.Webhook))
		if failure := takeNotifyFailure(home); failure != "" {
			fmt.Fprintln(stdout, failure)
		}
		return nil
	case len(args) == 1 && args[0] == "--clear":
		return tools.SetWebhook(tools.File(home), "")
	case len(args) == 1 && !strings.HasPrefix(args[0], "-"):
		if err := connectWebhook(home, args[0]); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Sent a test message. Claude Code can now message you there.")
		return nil
	}
	return errToolsNotifyUsage
}

// connectWebhook keeps an address only once it has taken a message.
func connectWebhook(home, address string) error {
	address = strings.TrimSpace(address)
	test := webhook.Message{Kind: webhook.Done, Title: "Notify is set up", Sections: []webhook.Section{
		{Heading: "What comes here", Text: "Claude Code messages you here when it needs your answer, and when long work has finished or failed."},
		{Heading: "Turn it off", Text: "`hunkyard tools off notify`"},
	}}
	if err := webhook.Send(address, test); err != nil {
		return err
	}
	if err := tools.SetWebhook(tools.File(home), address); err != nil {
		return err
	}
	return switchClaudeTool(home, tools.Notify, true)
}
