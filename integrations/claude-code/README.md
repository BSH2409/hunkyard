# Hunkyard for Claude Code

![Hunkyard](assets/icon.png)

Hunkyard opens your local changes, a commit range or a Markdown plan in a browser page where you comment inline on lines, the way you would on a pull request. When you publish the review, your comments go back to the Claude Code session that started it. Claude revises the code, replies in the threads and opens the next round. The loop ends only when you approve.

This plugin teaches Claude Code how to drive that loop, and how to save your lasting corrections as rules. With Hunkyard's optional hooks, later sessions receive those rules, and guards can block a commit or push that breaks one. The work is done by the `hunkyard` command-line program, which you install separately.

## Requirements

The plugin contains instructions only. Every feature runs the `hunkyard` binary, which must be on the `PATH` of the computer Claude Code runs on. Without it, the `hunkyard` skill tells you how to install it and stops.

Install it on Linux or macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/BSH2409/hunkyard/main/install.sh | bash
```

The installer downloads the latest release from GitHub, verifies its SHA-256 checksum and installs it to `~/.local/bin`. On Windows, download a binary from the [releases page](https://github.com/BSH2409/hunkyard/releases/latest). To build from source, see the [main README](https://github.com/BSH2409/hunkyard#quick-start).

Check it with `hunkyard --version`.

## Install the plugin

```sh
claude plugin marketplace add BSH2409/hunkyard
claude plugin install hunkyard@hunkyard
```

Update later with `claude plugin marketplace update hunkyard` and `claude plugin update hunkyard@hunkyard`. Update the binary with `hunkyard update`.

## What it adds

| Skill | Started by | What it does |
| --- | --- | --- |
| `hunkyard` | `/hunkyard`, asking for a Hunkyard review, or stating or asking about a coding preference | Opens the browser review and processes each round of feedback until you approve; saves reusable corrections as preference rules, and finds, changes and tidies them |

The plugin has no hooks and changes no settings when installed. Hunkyard starts only when you ask for it.

## Example prompts

- `/hunkyard` — review my current uncommitted changes.
- `/hunkyard HEAD~3..HEAD` — review the last three commits.
- "Open docs/plan.md in Hunkyard so I can comment on the plan."
- "Show my Hunkyard preference rules."

## What runs on your machine

Everything happens locally. This section lists everything the plugin and the `hunkyard` binary run, write and send.

**Commands.** The skills run `hunkyard` subcommands in Claude's Bash tool, with the same permissions as any other command Claude runs. Their output can name the next command to run; that text comes from the program on your computer. A review runs in the background while you comment.

**A local web server.** A review starts a background `hunkyard` daemon that serves the review page. By default it listens on port 5000 on every network interface (`0.0.0.0`), and the page's API has no authentication. Pass `--host 127.0.0.1`, or set `HUNKYARD_HOST=127.0.0.1` or `"host": "127.0.0.1"` in `~/.hunkyard.config.json`, to keep it to this machine. Live and preview reviews also listen on the next port. After 30 minutes without activity the daemon pauses and frees the port, and it exits after you approve. `hunkyard stop` stops it.

**Files written.**

- `~/.hunkyard/`: review comments, session records, local usage stats (turn off with `"disable_stats": true`), an opt-in usage log (off unless `"telemetry": true`, and never sent anywhere) and the update-check cache. Untouched reviews are deleted after 14 days.
- The preference store in `~/.hunkyard/preferences/` (or `$HUNKYARD_PREFERENCES_HOME/preferences/`), when you save preferences.

**Changes to Claude Code and system settings.** Only when you ask:

- `hunkyard preferences install-hook --host claude` adds `SessionStart`, `UserPromptSubmit`, `SubagentStart`, `PreToolUse`, `PostToolUse`, `PostToolUseFailure` and `Stop` hooks to `~/.claude/settings.json` (or `$CLAUDE_CONFIG_DIR/settings.json`), and Hunkyard's spinner verbs and tips. The hooks deliver your rules, block a command that breaks a guard you have set, such as a commit or a push, run rule checks at the end of a turn, and wake an idle session when review feedback is published.
- The same command sets `statusLine` when you have none, and installs [Hunkyard tools](../../docs/guide.md#hunkyard-tools): it writes the `hunkyard-tools` plugin to `~/.hunkyard/claude-code-mods/` and runs `claude plugin install`, also in your other Claude Code profiles that have Hunkyard's hooks.
- `hunkyard preferences install-cron` adds an hourly crontab entry for preference maintenance.
- `plan_approve_mode` in `~/.hunkyard.config.json` lets an approved plan review switch Claude Code's permission mode for the session. It is off unless you set it, and only takes effect if you wire Hunkyard's plan hook into your own settings ([details](https://github.com/BSH2409/hunkyard/blob/main/integrations/README.md#claude-code-plan-approval-mode)).

**Data sent off this machine.**

- Review content stays local unless you use one of the features below. Hunkyard's own HTTP client refuses all other outbound connections.
- **Update check.** Once a day, interactive `hunkyard` commands run in a terminal check GitHub for a new release, and `hunkyard update` downloads one. Both contact only `github.com`, `objects.githubusercontent.com` and `release-assets.githubusercontent.com`. Commands that Claude runs never check. Turn the check off with `"no_update_check": true` or `HUNKYARD_NO_UPDATE_CHECK=1`.
- **Preference tools you start.** The Preference Yard's auto resolve, Polish and check writing, and the maintenance job once you configure it, send rules and the feedback behind them to the `claude` or `codex` CLI you have installed and configured. That can include short code excerpts. Maintenance also sends samples of edited code to grade pack rules. That CLI talks to its provider under your existing account. Nothing is sent unless you start these tools or configure the job.
- **Agents you invite to a review's chat.** Each message sends the recent conversation and up to 64 KB of the reviewed files to that CLI, and so to its provider. No agent is invited by default.
- **Packs and kits from a Git URL.** Installing or updating one runs `git clone` on that address.
- Pages under review in live or preview mode load their own resources, as they would in your browser. Set `HUNKYARD_BLOCK_EXTERNAL=1` to keep them local.

See the [privacy policy](https://github.com/BSH2409/hunkyard/blob/main/PRIVACY.md) for details.

## Troubleshooting

- **"hunkyard: command not found"**: install the binary (see Requirements) and open a new terminal so `~/.local/bin` is on your `PATH`.
- **Port 5000 in use**: the review starts on a free port and prints its address. If your browser can reach only some ports, list them in `~/.hunkyard/available-ports`, one per line.
- **Review page doesn't open**: the background command prints the URL; open it yourself. In Docker, publish the port with `-p 127.0.0.1:5000:5000`.
- **Check the setup**: `hunkyard doctor` checks the skill, the hooks, the preference store and your settings, and fixes what it can. `hunkyard doctor --json` prints the checks.

## Support

Report problems and ask questions at [github.com/BSH2409/hunkyard/issues](https://github.com/BSH2409/hunkyard/issues). Include the output of `hunkyard --version`.

## License

MIT. See [LICENSE](LICENSE).
