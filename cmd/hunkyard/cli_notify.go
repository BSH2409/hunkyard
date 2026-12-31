package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/detached"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

const notifyUsage = `Usage: hunkyard notify [--kind waiting|done|failed] < MESSAGE

Send a message to the chat webhook you set with hunkyard tools notify URL.
Your agent runs this when it needs you, or has finished long work, while you are
away: nothing is sent within 3 minutes of your last typing there, or the time set
in hunkyard tools. It returns at once and sends in the background; the next call
reports a message that failed.

The first line of the message is its title. The rest is Markdown, and each
"## Heading" starts a section:

  hunkyard notify --kind waiting <<'EOF'
  Which database should the export use?

  ## What I need
  Pick one, and I continue.

  ## Options
  - **Postgres:** already running
  - **Redis:** faster, lost on a restart
  EOF

Options:
  --kind KIND  waiting (default), done or failed

To review a folder named notify, use hunkyard ./notify.`

const toolsNotifyUsage = `Usage: hunkyard tools notify [URL | --clear]

Set the chat webhook that hunkyard notify posts to, and switch Notify on. A test
message goes there first. Quote the URL. Without one, show which host is set, or
how to get a webhook in Google Chat. --clear removes it.

Any other webhook that accepts {"text": "…"} works too, without the layout and
the threads.`

var errToolsNotifyUsage = errors.New("unknown arguments")

func runNotify(args []string) {
	parser := flag.NewFlagSet("notify", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	kind := parser.String("kind", string(webhook.Waiting), "waiting, done or failed")
	if parser.Parse(args) != nil || parser.NArg() > 0 {
		fmt.Fprintln(os.Stderr, notifyUsage)
		clicmd.ExitCode(2)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
	// notifyFrom reports a file that cannot be read.
	switches, _ := tools.Read(tools.File(home))
	if ago, isHere := userActiveAgo(time.Now(), time.Duration(switches.Number(tools.NotifyQuietMinutes))*time.Minute); isHere {
		fmt.Printf("Not sent: the user was active in this session %s ago, so tell them there\n", ago.Round(time.Second))
		return
	}
	if err := notifyFrom(home, os.Stdin, webhook.Kind(*kind)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
	fmt.Println("Sending in the background")
}

// userActiveAgo reads when the user last typed or sent a prompt, which the plugin
// in Claude Code keeps in the environment.
func userActiveAgo(now time.Time, awayAfter time.Duration) (ago time.Duration, isHere bool) {
	activeAt, err := strconv.ParseInt(os.Getenv("HUNKYARD_USER_ACTIVE_AT"), 10, 64)
	if err != nil {
		return 0, false
	}
	ago = now.Sub(time.UnixMilli(activeAt))
	if ago >= awayAfter {
		return 0, false
	}
	return ago, true
}

func notifyFrom(home string, input io.Reader, kind webhook.Kind) error {
	text, err := io.ReadAll(input)
	if err != nil {
		return err
	}
	message, err := webhook.Parse(kind, string(text))
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if failure := takeNotifyFailure(home); failure != "" {
		fmt.Println(failure)
	}
	return startNotification(home, cwd, message)
}

// startNotification leaves the network to a process of its own, because the agent
// waits for this one.
func startNotification(home, cwd string, message webhook.Message) error {
	switches, err := tools.Read(tools.File(home))
	switch {
	case err != nil:
		return err
	case switches.Webhook == "":
		return errors.New("no webhook is set. The user can set one: hunkyard tools notify URL")
	case !switches.IsOn(tools.Claude, tools.Notify):
		return errors.New("notify is off. The user can switch it on: hunkyard tools on notify")
	}
	encoded, err := json.Marshal(withOrigin(cwd, message))
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	input, output, err := os.Pipe()
	if err != nil {
		return err
	}
	defer output.Close()
	command := exec.Command(executable, "_notify-send")
	command.Stdin = input
	err = detached.Start(command)
	input.Close()
	if err != nil {
		return err
	}
	_, err = output.Write(encoded)
	return err
}

func runNotifySend([]string) {
	home, err := os.UserHomeDir()
	if err == nil {
		err = sendNotification(home, os.Stdin)
	}
	if err != nil {
		clicmd.ExitCode(1)
	}
}

func notifyFailureFile(home string) string {
	return filepath.Join(home, ".hunkyard", "tools", "notify-failure")
}

// sendNotification keeps a failure for the next hunkyard notify, since nobody
// waits for this process.
func sendNotification(home string, input io.Reader) error {
	var message webhook.Message
	if err := json.NewDecoder(input).Decode(&message); err != nil {
		return err
	}
	switches, err := tools.Read(tools.File(home))
	if err == nil {
		err = webhook.Send(switches.Webhook, message)
	}
	if err != nil {
		failure := fmt.Sprintf("An earlier message did not arrive (%s): %v", message.Title, err)
		return errors.Join(err, config.AtomicWriteFile(notifyFailureFile(home), []byte(failure), 0o600))
	}
	return nil
}

func takeNotifyFailure(home string) string {
	failure, err := os.ReadFile(notifyFailureFile(home))
	if err != nil {
		return ""
	}
	_ = os.Remove(notifyFailureFile(home))
	return string(failure)
}

func withOrigin(cwd string, message webhook.Message) webhook.Message {
	message.Project, message.Branch = projectOf(cwd)
	message.Thread = feedback.LaunchingSession()
	return message
}

// projectOf names a linked worktree by its repository.
func projectOf(cwd string) (name, branch string) {
	common, err := exec.Command("git", "-C", cwd, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return filepath.Base(cwd), ""
	}
	current, _ := exec.Command("git", "-C", cwd, "branch", "--show-current").Output()
	return strings.TrimSuffix(filepath.Base(strings.TrimSuffix(strings.TrimSpace(string(common)), "/.git")), ".git"), strings.TrimSpace(string(current))
}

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
