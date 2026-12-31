package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/live"
	"github.com/BSH2409/hunkyard/internal/localonly"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/preview"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/yardtui"

	"golang.org/x/term"
)

type commandDescriptor struct {
	name     string
	handler  func([]string)
	help     string
	helpFn   func()
	hidden   bool
	bareHelp bool
}

const preferencesUsage = `Usage: hunkyard preferences <command> [options]

Browse and inspect
  yard [--no-mouse] [--root DIR]
                        Open the terminal Yard on the suggestions.
                        A auto resolves a suggestion with the claude or codex CLI.
                        P polishes the rules of a scope.
  list                  List rules and pending observations.
  search | select       Find rules or select a persona.
  status | doctor       Inspect the preference store and maintenance schedule.
  audit | build         Audit rules or rebuild generated personas.
  export --scope repository --to FILE
                        Write the repository's own rules as Markdown.

Curate rules
  accept | pin | unpin | restore | resolve RULE_ID
  retire RULE_ID
  rescope RULE_ID --scope S [--repo-key K | --cwd DIR]
  edit RULE_ID [--directive TEXT] [--surface S]...
  merge --into RULE_ID --from RULE_ID...
  separate RULE_ID RULE_ID...
  ignore OBSERVATION_ID
  create --directive TEXT --scope S --surface S... [--from OBSERVATION_ID]
         [--repo-key K | --cwd DIR] [--prefer TEXT --avoid TEXT]
  For edit and merge, use --prefer TEXT --avoid TEXT or --no-example.
  Only the user may run edit, merge, resolve, rescope, retire or unpin.

Learn which rules you need
  learning on [--yes]   Send the rules you needed on similar prompts. Says what
                        is kept and sent, and asks first.
  learning status       Show how many prompts are judged and whether it is active.
  learning off [--forget]
                        Stop; --forget also deletes what was kept and learned.
  Only the user may turn it on or off.

Manage packs and kits
  pack list | show NAME [--topic TOPIC] | scores | grade [--limit N]
  pack install SOURCE [--yes] | update [NAME...] [--yes]
  pack import DIR [--path DIR | --remote PATTERN]
  pack export --name NAME --version VERSION --out DIR
  pack seal DIR --name NAME --version VERSION
  pack enable | disable | remove NAME
  pack reach NAME (--path DIR | --remote PATTERN | --everywhere)
  pack mute | unmute NAME KEY
  kit install SOURCE --kit FILE [--with NAME|*] [--yes]
  kit list | remove NAME
  Install sources are local directories or URLs of the form URL#ref//folder.
  Install and update preview changes unless you pass --yes.

Maintain the store
  maintain --proposal FILE (--dry-run | --due | --force)
  maintain --auto [--background | --polish-all] [--polish-now]
  Auto maintenance uses preferences_maintenance from the global config.
  With automatic polish enabled, it also polishes when due.
  --polish-now skips the interval, and --polish-all covers every scope.
  --background starts maintenance and returns immediately. With --polish-now,
  it starts only polish.
  status --json reports the next maintenance and polish runs.

Integration commands
  capture | migrate | install-hook | install-cron | hook | guard | allow
  check | statusline`

var commandRegistry = []commandDescriptor{
	{name: "yard", handler: func(args []string) { runYard(yardtui.HomeCommand, args) }, help: yardUsage},
	{name: "doctor", handler: runDoctor, help: doctorUsage},
	{name: "tools", handler: runTools, help: toolsUsage},
	{name: "handoff", handler: runHandoff, help: handoffUsage},
	{name: "notify", handler: runNotify, help: notifyUsage},
	{name: "undo", handler: runUndo, help: undoUsage},
	{name: "preferences", handler: func(args []string) {
		if len(args) > 0 && args[0] == "yard" {
			runYard(yardtui.PreferencesCommand, args[1:])
		}
		terminal := term.IsTerminal(int(os.Stdout.Fd()))
		if terminal && len(args) == 0 {
			fmt.Fprintln(os.Stderr, preferencesUsage)
			clicmd.ExitCode(2)
		}
		code := preferences.Run(args, os.Stdin, os.Stdout, os.Stderr)
		if code == 0 {
			addToolsAfterHooks(args, os.Stderr)
			if len(args) > 0 && args[0] == "install-hook" && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd())) {
				if err := preferences.OfferLearning(os.Stdin, os.Stderr); err != nil {
					fmt.Fprintf(os.Stderr, "Could not save your answer: %v\n", err)
				}
			}
		}
		if terminal && code == 2 {
			fmt.Fprintln(os.Stderr, "Run hunkyard preferences --help to see the commands and their options.")
		}
		clicmd.ExitCode(code)
	}, bareHelp: true, help: preferencesUsage},
	{name: "feedback", handler: runFeedback, help: "Usage: hunkyard feedback <await|learn|ack> --session ID [--once] [--timeout 45s] [--max-wait 9m] [--batch ID] [--decisions FILE] [--json]\n\nReceive or acknowledge locally published feedback in the launching CLI session.\nawait keeps waiting, renewing its requests silently, until feedback is published. Run it once as a background task and wait for that task; do not poll or loop.\nAfter --max-wait (default 9m, under Claude Code's 10-minute background limit; 0 for no limit), or when stopped, it prints pending with next_command, the command to run again.\n--once waits a single request and prints pending when it times out. --timeout (at most 45s) bounds each request.\n--follow is still accepted; it is the default."},
	{name: "completion", handler: runCompletion, help: completionUsage},
	{name: "install", handler: runInstall, helpFn: printInstallUsage},
	{name: "config", handler: runConfig, bareHelp: true, helpFn: config.PrintConfigHelp},
	{name: "check", handler: func([]string) { runCheck() }, help: `Usage: hunkyard check

Check installed integrations for missing or stale configuration.`},
	{name: "pr", handler: runPR, help: `Usage: hunkyard pr <num|url>

Open a GitHub pull request for review.`},
	{name: "pull", handler: runPull, help: `Usage: hunkyard pull [--session <id>] [--output <dir>] [number|url]

Fetch PR comments into the local review file.`},
	{name: "push", handler: runPush, help: `Usage: hunkyard push [options] [number|url]

Post local comments as a PR review.

Options:
      --session <id>     Target an active review session
      --dry-run          Preview without posting
  -e, --event <type>     comment, approve, or request-changes
  -m, --message <text>   Review-level message
  -o, --output <dir>     Hunkyard data root for reviews`},
	{name: "annotate", handler: runAnnotate, help: annotateUsage},
	{name: "ask", handler: runAsk, help: askUsage},
	{name: "checklist", handler: runChecklist, help: checklistUsage},
	{name: "comment", handler: runComment, help: `Usage: hunkyard comment [options] <body>
       hunkyard comment [options] <path> <body>
       hunkyard comment [options] <path>:<line[-end]> <body>
       hunkyard comment [options] --selector <css> [--route <path>] <body>
       hunkyard comment [options] --reply-to <id> [--resolve] <body>
       hunkyard comment [options] --json [--file <path>]
       hunkyard comment [options] --clear

Add, reply to, bulk import, or clear review comments.
Live reviews and HTML preview use --selector to pin a DOM element.

Options:
  -o, --output <dir>     Hunkyard data root for reviews
      --author <name>    Comment author
      --plan <name>      Target a stored plan review
      --session <id>     Target an active review session (all comment modes)
      --reply-to <id>    Reply to an existing comment
      --resolve          Resolve the parent after replying
      --path <path>      File path for a reply
      --selector <css>   CSS selector for a live or preview pin
      --route <path>     Page path for that pin
      --json             Read bulk comments as JSON
  -f, --file <path>      Read JSON from a file
      --scope <mode>     Override comment focus scope`},
	{name: "comments", handler: runComments, help: `Usage: hunkyard comments [--session <id>] [--json] [--all] [review]

List unresolved comments, with review-level comments first.`},
	{name: "review", handler: runReview, help: `Usage: hunkyard review [options] [file|dir...]

Open an inline review for git changes, a commit range, a PR, or files.

Options:
      --pr <num|url>          Review a GitHub pull request
      --range <base>..<head>  Review a commit range
      --base-branch <branch>  Override the diff base
      --no-open               Do not open a browser
  -o, --output <dir>          Hunkyard data root for reviews`},
	{name: "live", handler: live.RunLive, help: `Usage: hunkyard live [options] <url>

Review a running web application in live mode.

Options:
  -p, --port <port>        Port to listen on
      --host <host>        Host to listen on
      --public-url <url>   Advertised base URL
      --allow-unauthenticated-network
                           Allow non-loopback --host or --public-url
      --skills-file FILE   Trusted skill catalog supplied by the launching host
      --cookie <value>     Forward a Cookie header
      --cookie-file <path> Read cookies from a file
      --cdp-url <url>      Reuse cookies from Chrome DevTools
      --no-open            Do not open a browser
  -q, --quiet              On success, suppress connect/start status, tips, and session summary`},
	{name: "preview", handler: preview.RunPreview, help: `Usage: hunkyard preview [options] <file.html>

Review a local HTML file in preview mode.

Options:
  -p, --port <port>       Port to listen on
      --host <host>       Host to listen on
      --public-url <url>  Advertised base URL
      --allow-unauthenticated-network
                          Allow non-loopback --host or --public-url
      --skills-file FILE  Trusted skill catalog supplied by the launching host
      --no-open           Do not open a browser
  -q, --quiet             On success, suppress connect/start status, tips, and session summary`},
	{name: "plan", handler: runPlan, help: `Usage: hunkyard plan [--name <slug>] [options] <file>
       echo "content" | hunkyard plan [--name <slug>] [options]

Create or continue a plan-file review. If --name is omitted, hunkyard derives it
from the plan content.

With --no-wait, hunkyard saves the plan as its next version and exits without
starting a review (no version is added when the content is unchanged). It
prints the slug, for use with hunkyard comment --plan <slug>.

Options:
      --host <host>       Host to listen on
      --public-url <url>  Advertised base URL
      --allow-unauthenticated-network
                          Allow non-loopback --host or --public-url
  -p, --port <port>       Port to listen on
      --skills-file FILE  Trusted skill catalog supplied by the launching host
      --no-open           Do not open a browser
      --no-wait           Save the version and exit; do not start a review
  -q, --quiet             On success, suppress connect/start status, tips, and session summary`},
	{name: "stop", handler: runStop, help: `Usage: hunkyard stop [--session ID | --all] [file...]

Stop the review daemon for the current session. Specify files to target an
exact file-mode session, or use --all to stop every daemon.`},
	{name: "status", handler: runStatus, help: `Usage: hunkyard status [--json]

Show active session IDs and review paths, daemon status, and comment counts.`},
	{name: "resume", handler: runResume, help: `Usage: hunkyard resume [--list | <id>] [review options]

Pick a stored review to reopen. Without arguments this shows an interactive
list of every review in ~/.hunkyard/reviews, newest first, and reconnects to the
one you choose — restarting its daemon in the directory it came from when that
daemon has stopped. Pass a session ID to skip the picker.

Options:
  -l, --list               Print the list instead of opening the picker

Any other option is passed through to the review, so flags like --no-open work.
Reviews stored outside ~/.hunkyard/reviews are not listed: reopen a plan with
hunkyard plan --name <slug>, and an --output review with hunkyard --session <id>.`},
	{name: "inbox", handler: runInbox, help: inboxUsage},
	{name: "stats", handler: session.RunStats, help: `Usage: hunkyard stats [--days N] [--json]

Show lifetime review statistics and how the reviews of the last N days went
(default 30, 0 for all time): rounds, comments per round, time to approve,
comments by label and resolution, repositories, and the learned rules most
often behind comments.`},
	{name: "cleanup", handler: runCleanup, help: `Usage: hunkyard cleanup [--days N] [--force]

Delete stale review files. The default age is seven days.`},
	{name: "update", handler: runUpdate, help: updateUsage},
	{name: "telemetry", handler: runTelemetry, help: telemetryUsage},
	{name: "_notify-send", handler: runNotifySend, help: "Usage: hunkyard _notify-send < MESSAGE.json\n\nPost a message for hunkyard notify (started in the background).", hidden: true},
	{name: "_post-update", handler: runPostUpdate, help: "Usage: hunkyard _post-update --from VERSION\n\nFinish an update: run by the previous binary after the swap.", hidden: true},
	{name: "_review-requests", handler: runReviewRequestsPoll, help: "Usage: hunkyard _review-requests\n\nLook for review requests on GitHub and start the worker (run by cron every minute, and polls twice).", hidden: true},
	{name: "_review-requests-worker", handler: runReviewRequestsWorker, help: "Usage: hunkyard _review-requests-worker\n\nReview what _review-requests found, one pull request at a time.", hidden: true},
	{name: "_tools-hook", handler: runToolsHook, help: toolsHookUsage, hidden: true},
	{name: "_update-check", handler: runUpdateCheck, help: "Usage: hunkyard _update-check [--daily]\n\nLook up the latest release and install a newer one, unless auto_update is off (started in the background).\nWith --daily, do so at most once a day, look for rule pack updates too, and print what is left to install as JSON.", hidden: true},
	{name: "_release-info", handler: runReleaseInfo, help: "Usage: hunkyard _release-info\n\nPrint this binary's release.json.", hidden: true},
	{name: "plan-hook", handler: runPlanHookCommand, help: `Usage: hunkyard plan-hook [--mode claude|codex]

Run the internal plan hook.`, hidden: true},
	{name: "_serve", handler: runServe, help: `Usage: hunkyard _serve [options]

Run the internal foreground review server.`, hidden: true},
}

func dispatchCLI(args []string) (bool, error) {
	return dispatchWithRegistry(args, commandRegistry)
}

func dispatchWithRegistry(args []string, registry []commandDescriptor) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "--help", "-h":
		printHelp()
		return true, nil
	case "--version", "-v":
		printVersion()
		return true, nil
	case "help":
		return true, printRequestedHelp(args[1:], registry)
	}

	command, ok := findCommand(registry, args[0])
	if !ok {
		return false, nil
	}
	commandArgs := args[1:]
	if len(commandArgs) > 0 && (isHelpFlag(commandArgs[0]) || command.bareHelp && commandArgs[0] == "help") {
		printCommandHelp(command)
		return true, nil
	}
	hook := isHookInvocation(command.name, commandArgs)
	if hook {
		markHookProcess()
	}
	// plan-hook is a hook process that blocks on a review: it records a start
	// like the other blocking commands, the preference hooks record their own events.
	if !hook || command.name == "plan-hook" {
		startCommandTelemetry(commandTelemetryName(command.name, commandArgs), commandArgs)
	}
	command.handler(commandArgs)
	endCommandTelemetry(0)
	return true, nil
}

func printRequestedHelp(args []string, registry []commandDescriptor) error {
	if len(args) == 0 {
		printHelp()
		return nil
	}
	command, ok := findCommand(registry, args[0])
	if !ok {
		return fmt.Errorf("unknown help topic %q", strings.Join(args, " "))
	}
	if len(args) > 1 {
		return fmt.Errorf("unknown help topic %q", strings.Join(args, " "))
	}
	printCommandHelp(command)
	return nil
}

func findCommand(registry []commandDescriptor, name string) (commandDescriptor, bool) {
	for _, command := range registry {
		if command.name == name {
			return command, true
		}
	}
	return commandDescriptor{}, false
}

func isHelpFlag(arg string) bool {
	return arg == "--help" || arg == "-h"
}

func printCommandHelp(command commandDescriptor) {
	if command.helpFn != nil {
		command.helpFn()
		return
	}
	fmt.Fprintln(os.Stderr, command.help)
}

func printHelp() {
	fmt.Fprintf(os.Stderr, `hunkyard — review your coding agent's work and teach it your rules (Claude Code and Codex)

  hunkyard yard                       See what is waiting for you, in the terminal
  hunkyard doctor                     Check the setup, fix it and change settings

Review:
  hunkyard                            Review working changes in the current repository
  hunkyard --range START..END          Compare exactly two commits
  hunkyard --range START...END         Compare END against the merge base with START
  hunkyard FILE [...]                 Review local files
  hunkyard --session ID               Reconnect or start the next requested review round
  hunkyard plan --name NAME FILE      Review a local plan

CLI feedback:
  hunkyard feedback await --session ID --json   Wait for published feedback (run in the background)
  hunkyard feedback learn --session ID --batch ID --decisions FILE --json
  hunkyard feedback ack --session ID --batch ID --json
  hunkyard comment --session ID --reply-to ID --author NAME 'Reply'
  hunkyard comments --session ID --json
  hunkyard annotate --format sarif FILE  Import tool findings and coverage into the review
  hunkyard ask --session ID --option A --option B 'Question?'  Ask the reviewer to decide
  hunkyard checklist --session ID --file PATH  Replace a live review checklist (- reads stdin)

Setup and management:
  hunkyard install --global codex      Install the hunkyard skill for Codex
  hunkyard install --global claude     Install the hunkyard skill for Claude Code
  hunkyard preferences COMMAND        Capture, select, audit, maintain, or migrate preferences
  hunkyard handoff                    Continue this folder's session in the other agent
  hunkyard notify                     Send a message to your chat webhook
  hunkyard status --json              List local review sessions
  hunkyard stop --session ID          Stop an owned review daemon
  hunkyard cleanup --days N           Clean eligible old review files
  hunkyard config                    Inspect local configuration
  hunkyard completion SHELL          Print Tab completion for Bash, Zsh, or Fish
  hunkyard telemetry on|off|status|summary|export  Opt-in local usage log
  hunkyard help COMMAND              Show command options

Options:
  -p, --port PORT          Listen port (default: 5000; 0 chooses a free port)
      --host HOST         Listen address (default: 0.0.0.0; loopback: 127.0.0.1)
      --allow-unauthenticated-network
                          Allow wildcard binding (enabled by default)
      --range RANGE       Exact START..END or merge-base START...END comparison
      --skills-file FILE  Trusted skill catalog supplied by the launching host
      --session ID        Existing review session
      --base-branch NAME  Local base branch
  -o, --output DIR        Review data root (default: ~/.hunkyard)
      --no-open           Print the local URL without opening a browser
  -q, --quiet             Suppress connection/status tips
  -v, --version           Print version

Environment:
  HUNKYARD_PORT           Default port override
  HUNKYARD_HOST           Listen address override
  HUNKYARD_ALLOW_UNAUTHENTICATED_NETWORK=1
                          Allow wildcard binding (default: 1; 0 disables it)
  HUNKYARD_OWNER_ID       Stable launching host identity, such as codex:SESSION or claude:SESSION
  HUNKYARD_PREFERENCES_HOME
                          Folder that holds preferences/ (default: ~/.hunkyard)
  CODEX_HOME             Codex configuration folder (default: ~/.codex)

Reviews and rules are stored on this machine. Auto resolve, Polish, automatic
maintenance and agents invited to a review's chat run your claude or codex CLI,
which contacts its own provider.

Commands: %s
Agents: %s
Source: https://github.com/BSH2409/hunkyard
`, strings.Join(visibleCommandNames(), ", "), strings.Join(availableIntegrations(), ", "))
}

func visibleCommandNames() []string {
	var names []string
	for _, command := range commandRegistry {
		if !command.hidden && (!localonly.Enabled() || localonly.ValidateArgs([]string{command.name, "--help"}) == nil) {
			names = append(names, command.name)
		}
	}
	return names
}

func runPlanHookCommand(args []string) {
	mode := "claude"
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--mode":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "Error: --mode requires a value")
				clicmd.ExitCode(1)
			}
			i++
			mode = args[i]
		case strings.HasPrefix(arg, "--mode="):
			mode = strings.TrimPrefix(arg, "--mode=")
		default:
			fmt.Fprintf(os.Stderr, "Unknown plan-hook flag: %s\n", arg)
			clicmd.ExitCode(1)
		}
	}

	switch mode {
	case "claude", "":
		runPlanHook()
	case "codex":
		runCodexPlanHook()
	default:
		fmt.Fprintf(os.Stderr, "Unknown plan-hook mode: %s\n", mode)
		clicmd.ExitCode(1)
	}
}

func printVersion() {
	line := "hunkyard " + buildinfo.Version
	var details []string
	if buildinfo.Date != "unknown" {
		details = append(details, buildinfo.Date)
	}
	if buildinfo.Commit != "unknown" {
		short := buildinfo.Commit
		if len(short) > 7 {
			short = short[:7]
		}
		details = append(details, short)
	}
	if len(details) > 0 {
		line += " (" + strings.Join(details, ", ") + ")"
	}
	fmt.Println(line)
	fmt.Println("Inline code review for AI agent workflows")
}
