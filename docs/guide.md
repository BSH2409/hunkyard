# Hunkyard guide

Start with the [README](../README.md) for an overview and quick start.

- [Install a release](#install-a-release), [set up and check](#set-up-and-check), [Hunkyard tools](#hunkyard-tools), [connect your agent](#connect-the-launching-cli-session), [configuration](#configuration)
- [Reviews](#reviews): scopes, review tools, live mode, inbox and idle pause
- [Coding preferences](#go-backed-coding-preferences): how rules are learned and delivered, [guards](#guards), [checks](#checks-of-your-own), maintenance
- [Team packs](#team-packs): install, share, limit and write packs
- [The Yard](#the-yard): reviews and rules in the terminal
- [Telemetry](#telemetry), [local-only behavior](#local-only-behavior), [development](#development)

## Install a release

On Linux or macOS, install the latest release without cloning the repository:

```sh
curl -fsSL https://raw.githubusercontent.com/BSH2409/hunkyard/main/install.sh | bash
```

The installer supports x86_64 and ARM64, including WSL. It checks for Git, curl, standard shell utilities, and a SHA-256 tool (`sha256sum` or `shasum`). It downloads the release binary and its checksums from GitHub over HTTPS, verifies the checksum, and checks that the binary runs before replacing an existing installation. A failed download or verification leaves the previous binary in place.

The default destination is `~/.local/bin`. For Bash, Zsh, and Fish, the installer adds the directory to PATH if needed and enables Tab completion when the installed release supports it. On Linux, Bash uses `~/.bashrc`. On macOS, it uses the first existing login file (`~/.bash_profile`, `~/.bash_login`, or `~/.profile`), or creates `~/.bash_profile`. Zsh uses `~/.zshrc` (or `$ZDOTDIR/.zshrc`), and Fish uses `~/.config/fish/config.fish` (or `$XDG_CONFIG_HOME/fish/config.fish`). Open a new terminal to load the changes. Other shells receive instructions to configure PATH themselves. No sudo is used, and agent integrations are installed separately.

To pin a release or use another absolute install directory:

```sh
curl -fsSL https://raw.githubusercontent.com/BSH2409/hunkyard/main/install.sh | HUNKYARD_VERSION=v2.6.2 bash
curl -fsSL https://raw.githubusercontent.com/BSH2409/hunkyard/main/install.sh | HUNKYARD_INSTALL_DIR="$HOME/bin" bash
```

### Shell completion

For manual setup, add the line for your shell to its startup file, or run it to enable completion in the current shell. In Zsh, load it after `compinit`.

| Shell | Startup file | Line to add |
| --- | --- | --- |
| Bash | `~/.bashrc` | `source <(hunkyard completion bash)` |
| Zsh | `~/.zshrc` | `source <(hunkyard completion zsh)` |
| Fish | `~/.config/fish/config.fish` | `hunkyard completion fish \| source` |

Tab suggests only the commands with an interactive terminal screen: `hunkyard doctor`, `hunkyard tools`, `hunkyard yard`, `hunkyard preferences yard` and `hunkyard resume`, and their options. Elsewhere Tab completes file names, for `hunkyard FILE`. `hunkyard help` lists every command.

### Update

```sh
hunkyard update                 # install the latest release, then finish the upgrade
hunkyard update --check         # report whether a newer release exists (add --json for a report)
hunkyard update --to v2.3.1     # install a specific release
hunkyard update --yes           # do not ask before an update that changes the preference store
```

`hunkyard update` follows the same steps as the installer: it downloads the release binary for your platform beside the current one, verifies it against the release's `checksums.txt`, checks that it reports the expected version, and only then swaps it in. The previous binary stays next to the new one as `hunkyard.old` until the next `hunkyard update` (on Windows, `hunkyard.old.exe` until the next run, since Windows locks it while the update runs; if a review daemon still runs it at the next update, it moves aside as `.hunkyard-retired-*` and a later run removes it); to go back by hand, move it over `hunkyard`. Run `hunkyard update` as yourself, not with sudo: it upgrades your own store and integrations. If the binary sits in a folder you cannot write, it asks you to reinstall into one you own. The new binary then upgrades the preference store, keeping a copy of the old store under `~/.hunkyard/preferences/backups/<time>-format-<N>/`, and refreshes the agent integrations already installed in your home directory. If that step fails, the previous binary is put back, and when the store was already upgraded the message names the backup to restore. A store that an earlier version kept in `~/.agents` moves to `~/.hunkyard/preferences/` in the same step, or back again if the step fails. The Claude Code hooks, the status line and the maintenance job in your crontab are pointed at the new folder; Codex hooks stay as they are, because Codex asks you to trust a hook again when its text changes, and `--root ~/.agents` keeps meaning the default store. When your own `CLAUDE.md` or `AGENTS.md` still names the old skill or folder, the update tells you the file and line and leaves the text to you. A text file named `~/.agents/hunkyard-preferences` stops a review server of the old version from starting a second store there, and the next `hunkyard update` removes it. Ctrl+C during the download leaves the installed binary untouched.

When a release changes the preference store so that the version you are replacing cannot read it afterwards, `hunkyard update` says so and asks first (`--yes` skips the question; without a terminal it stops and asks you to rerun with `--yes`). `--to` refuses a release that cannot read your current store and names the backup to restore before installing it with `HUNKYARD_VERSION`. Releases from before `hunkyard update` (1.x) cannot be installed with it; `--to` gives the installer command for them instead. Exit codes: 0 updated or already current, 1 failed with nothing changed, 2 not a release install.

`hunkyard update` works for release installs only. A `go install` build updates with `go install github.com/BSH2409/hunkyard/cmd/hunkyard@latest`, a Nix install through its profile or flake, and a checkout build with `git pull` and `go build`; `hunkyard update` prints the right command. Hunkyard 1.x has no `hunkyard update`: run the installer once to move to 2.x.

**Automatic updates.** A release install keeps itself up to date. Once a day, an interactive command or a Claude Code session with [Hunkyard tools](#hunkyard-tools) looks for a newer release, and Hunkyard then runs `hunkyard update --yes` in the background, also when the release changes the preference store (a copy of the old store is kept). It never does so in CI. To decide yourself, set `"auto_update": false` in `~/.hunkyard.config.json` (global only) or `HUNKYARD_AUTO_UPDATE=0`; do that too when you go back to an older release and want to stay on it.

While a newer release is not installed, because automatic updates are off or one failed, interactive commands such as `hunkyard`, `hunkyard status` and `hunkyard inbox` print one line on stderr. `hunkyard update` shows why an update fails. The check runs in the background and never delays the command; hooks, the review server, agent-facing commands, `--json` output and CI (`CI` set) never show it. Turn off the check, and with it automatic updates and the newer-release line in the Settings Updates pane, with `"no_update_check": true` in `~/.hunkyard.config.json` (global only) or `HUNKYARD_NO_UPDATE_CHECK=1`.

To uninstall, remove the installed `hunkyard` binary; review state and agent integrations remain in place.

Native Windows users can download the matching `.exe` from [GitHub Releases](https://github.com/BSH2409/hunkyard/releases/latest).

## Set up and check

`hunkyard doctor` opens one screen that shows what is wrong with the setup, fixes it and changes your settings:

| Tab | What it holds |
| --- | --- |
| Health | every check, what needs attention first |
| Agents | the skill, the preference hooks of Claude Code and Codex, and Hunkyard tools |
| Reviews, Preferences, Privacy | the settings in `~/.hunkyard.config.json`; the ones few people change are folded under **Advanced** |

| Key | What it does |
| --- | --- |
| `enter` | fixes the selected check, or changes the selected setting |
| `F` | fixes everything that can be fixed |
| `u` | returns a setting to its default by removing it from your config |
| `r` | checks again |
| `←` `→` `1`-`5` | switch tabs |
| `?` `q` | help, quit |

A fix first shows what it does and which files it changes, and runs after you confirm. For Claude Code it works on the profile `CLAUDE_CONFIG_DIR` names. A skill that came with a plugin, or whose folder is a link to another copy, is explained but not changed.

The detail of a setting shows its value, its default and where the value comes from. When a project's `.hunkyard.config.json` or an environment variable decides, it says that your config has no effect there; doctor changes only your own config. `prompts`, `hooks`, `live_cookie` and `vcs` are edited in the file. A config that is not valid JSON is named with its error and left alone; until you correct it, reviews listen on `127.0.0.1` only, unless `--host` or `HUNKYARD_HOST` says otherwise.

Doctor works without the network. It needs an interactive terminal on Linux or macOS; elsewhere, or with `--json`, it prints the checks and exits 1 when something needs attention. In the Yard, `D` opens it and `q` returns. To review a file named `doctor`, use `hunkyard ./doctor`.

## Hunkyard tools

Hunkyard tools are additions to Claude Code and [Codex](#hunkyard-tools-in-codex). For Claude Code they come as one plugin, `hunkyard-tools`, which is installed together with [Hunkyard's hooks](#hooks-and-delivery): by `hunkyard preferences install-hook --host claude`, by `hunkyard doctor`, and by `hunkyard update` in every Claude Code profile that has the hooks. The plugin needs Claude Code 2.1.287 or later.

| Tool | | What it adds to Claude Code | In Codex |
| --- | --- | --- | --- |
| `yard` | always on | `/hunkyard yard` or `/yard` opens [the Yard](#the-preference-yard) beside the conversation | `hunkyard yard` in a terminal |
| `statusline` | always on | A [status line of your own](#the-status-line): model, Git, limits, cost and more around [Hunkyard's events](#hooks-and-delivery), which are animated, and a note when new rules for an installed pack, or a Hunkyard release that did not [install itself](#install-a-release), are available | |
| `copy` | optional | Copy buttons under code blocks outside lists and quotes, and if you like under replies, shell commands, their output and files | built in: `/copy` |
| `usage` | optional | Context, limits and estimated cost at the end of your status line | built in: `/statusline` |
| `undo` | optional | `[undo]` under a shell command that changed files | optional: `hunkyard undo ID`, shown after the command |
| `command-guard` | optional | Blocks shell commands that discard work nobody can bring back | optional |
| `secret-guard` | optional | Blocks reading `.env` files, private keys and credential files | optional |
| `handoff` | optional | `/hunkyard handoff` gives the command that continues the session in Codex | `hunkyard handoff` in a terminal |
| `tests` | optional | Your test command runs after a turn that edited files, and a failure goes back to the agent once | optional |
| `devils-advocate` | optional | The agent [interviews you](#devils-advocate) before it builds: when you ask for it, as in "ask me questions first", and once in a session when a long message asks for a change | optional |
| `notify` | optional | Claude messages your chat when you are away and it needs you, or long work has finished or failed | |
| `review-requests` | optional | [Reviews a pull request](#review-requests) when someone asks for your review on GitHub, and messages your chat | the same switch |

```sh
hunkyard tools                 # the list, what each tool does, and its options
hunkyard tools on copy         # one tool, without the screen
hunkyard tools on undo --host codex  # the same tool in Codex
hunkyard tools --json          # the state of every tool
hunkyard tools set             # every option; add one to show it, and a value to change it
hunkyard tools tests 'make test'  # the command of Tests after edits in this repository
hunkyard tools notify 'URL'    # the chat webhook that Notify posts to
hunkyard tools reviews         # what Review requests has done, and the space it uses
hunkyard tools allow ID        # let a call that a guard blocked through once
hunkyard install claude-tools  # install the plugin, or turn it back on
```

In the list, `←` and `→` choose the agent, `enter` turns the selected tool on or off there, and `e` opens its options. A tool that is on but still lacks something, such as a test command or your trust in Codex, shows `needs setup`.

**Options.** They hold for both agents. `u` in the list, or `--clear` after `hunkyard tools set OPTION`, goes back to the default. Hunkyard's hooks refuse an agent that changes one.

| Option | Default | |
| --- | --- | --- |
| `statusline.*` | | [the status line](#the-status-line) |
| `copy.blocks` | `on` | a button under a code block |
| `copy.block-lines` | `1` | code blocks with fewer lines get none, 1 to 100 |
| `copy.strip-prompts` | `off` | copy only the commands of a shell block that has `$` prompts |
| `copy.fenced` | `off` | a second button that copies a code block with its fence and language |
| `copy.replies` | `off` | a button under Claude's text that copies it as Markdown |
| `copy.reply-lines` | `5` | replies with fewer lines get none, 1 to 100 |
| `copy.commands`, `copy.output` | `off` | buttons under a shell command that copy it, or what it printed |
| `copy.paths` | `off` | a button under a file that Claude read, wrote or edited that copies its path |
| `copy.label` | `text` | what a button reads: `text` is `copy`, `icon` is `⧉`, `both` is `⧉ copy` |
| `usage.context`, `usage.five-hours`, `usage.week`, `usage.cost` | `on` | the figures in the status line |
| `undo.keep-days` | `7` | how long a command can be undone, 1 to 90 days |
| `undo.max-megabytes` | `500` | disk space for each repository, 100 to 10000 MB |
| `command-guard.uncommitted-changes`, `.stashes`, `.branches`, `.force-pushes`, `.folders` | `on` | the losses that are blocked |
| `secret-guard.protect` | | more files the agent may not read |
| `secret-guard.allow` | | files it may read although they look like secrets |
| `tests.command` | | the test command of the current repository |
| `tests.minutes` | `2` | how long the tests may take, 1 to 9 minutes; at most 2 in Codex |
| `devils-advocate.long-requests` | `on` | also start by itself when a long message asks for a change |
| `devils-advocate.words` | `80` | how many words make a message long, 20 to 600 |
| `devils-advocate.questions` | `1` | how many questions one message may ask, 1 to 5 |
| `notify.webhook` | | where the messages go |
| `notify.quiet-minutes` | `3` | how long you must not have typed before a message is sent, 1 to 120 minutes |
| `review-requests.accounts` | | your GitHub logins to watch, separated by commas |
| `review-requests.repositories` | | where a request counts: `my-company/*, octocat/shop` |
| `review-requests.post` | `off` | request changes on GitHub instead of only telling you |
| `review-requests.agent` | `codex` | which agent reviews: `codex` or `claude` |
| `review-requests.model` | | the model, `gpt-6.2-sol` for Codex and `claude-opus-5-5` for Claude when empty; `hunkyard tools` lists those of the chosen agent, and choosing another agent there empties it |
| `review-requests.effort` | `medium` | `low`, `medium` or `high` |
| `review-requests.helper-model` | | the model of the helpers: `claude-sonnet-5-6` when an Opus model reviews, and otherwise the reviewing model; choosing another agent empties it |
| `review-requests.web-search` | `off` | `on` lets the agent search the web for public facts while it reviews |
| `review-requests.largest` | `100000` | the most changed lines it reviews, 100 to 100000; a diff over 20 MB is never reviewed |
| `review-requests.daily` | `100` | the most reviews in a day, 1 to 1000; one pull request gets at most 20 |

`secret-guard.protect` and `secret-guard.allow` take patterns separated by commas: `*.tfvars` matches a file name, `config/prod.yml` the end of a path, and `secrets/` everything in a folder of that name. A file that both name is allowed. A link is allowed only when the file it leads to is.

In Claude Code, `/hunkyard tools` opens the same list, without the options, beside the conversation, and any other `/hunkyard` still goes to the review skill. A tool you switch there works at once; one you switch in a terminal works from the next prompt. To do without the whole plugin, turn it off with `claude plugin disable hunkyard-tools@hunkyard-local`; updates leave it off.

**Copy.** Calls that Claude Code folds into one line, such as several reads in a row, show their buttons once you unfold them. Switching the tool on in `/hunkyard tools` puts a test text on the clipboard and asks whether you can paste it. Two settings often stop it: in iTerm2, **Settings > General > Selection > Applications in terminal may access clipboard**, and in tmux, `tmux set -s set-clipboard on`.

**Usage figures.** Your status line ends with `context 42%  5h 61%  week 18%  $3.20`: how full the context window is, how much of the five-hour and weekly limits is used, and what the session has cost by Claude Code's own estimate, which is not a bill. `hunkyard tools` chooses which of them show. A percentage turns amber at 75% and red at 90%, or where `statusline.amber` and `statusline.red` say. A figure that an item of [your status line](#the-status-line) shows already is left out, and so is one Claude Code does not send: a plan without limits has none, and nothing shows before the first reply. When the terminal is too narrow, the cost goes first, then the week, the five hours and the context, so your own text is never cut to make room. A status line of several lines gets the figures on its last line.

**Undo for commands.** While it is on, Hunkyard records the files of the Git working tree before and after each shell command. Under a command that changed any, `[undo]` asks once and then puts them back. `hunkyard undo` does the same in a terminal: it lists the commands that changed files in the repository, `hunkyard undo ID` shows the changes and asks (`--yes` does not), and `--json` prints either. When one of the files changed since, nothing is undone and the file is named. An undo can itself be undone, and commands that ran at the same time are one entry. Edits you make while a command runs, or waits for your approval, count as its changes. Not covered: files Git ignores, files over 50 MB, files outside the repository, submodules, commits and branch moves, databases and remote changes, and what a background command changes after it returns. The copies are in `~/.hunkyard/undo/`, readable only by you, for 7 days and up to 500 MB for each repository unless you change the options; they can hold secrets from files Git does not ignore, and `hunkyard undo --clear` deletes those of the current repository. Your index, branches and Git objects are not touched, and Git filters such as LFS do not run. A repository whose first snapshot takes over 200 MB, or where a snapshot takes over 5 seconds, is skipped, and `hunkyard undo` says so.

**Command guard.** It blocks a command only when there is something to lose, and names it, such as `discards uncommitted changes in 4 files`:

- `git reset --hard`, `git checkout`, `git restore` and `git switch --discard-changes` over uncommitted changes, and `git clean -f` with untracked files
- `git stash drop` and `git stash clear`, and `git branch -D` when no other branch, remote or tag has the commits; a squash-merged branch counts as unmerged
- a force push that overwrites commits on the remote, as last fetched. `--force-with-lease` passes, because Git refuses it when the remote has commits you never fetched
- `rm -r` of the whole disk, your home folder, or a repository with uncommitted changes, unpushed commits or stashes. Repositories in the temporary folder pass, unless the agent works in them

**Secret guard.** It blocks commands that print or upload a `.env` file, a private key, or a cloud, package or Git credential file, and Claude Code's Read and Grep on them. `.env.example` and similar files, public keys and certificates pass, and so does a command that only names the file or uses it, such as `ls .env`, `grep -q KEY .env` or `docker run --env-file .env`. A search of a whole folder is not checked, nor is a file you name with `@`.

**Allowing a blocked call.** Claude Code asks you first and holds the call for up to two minutes: **Allow once** runs it, and **Keep blocked** or an answer of your own goes to the agent. After two minutes the call is blocked and the agent goes on, but the question stays on screen. **Allow once** there, or **allow once** under the call, then asks the agent to repeat it. You can also run the command the agent shows you, `! hunkyard tools allow ID`; in Codex and in `claude -p`, which block at once, it is the only way. Your permission lets the same call through once, in the same session and folder, within 10 minutes. Hunkyard refuses an agent that runs it, or that switches a guard off. The guards reduce accidents and are not a security boundary: a program or script can still read a secret or delete work, and when a check fails, the call goes through.

**Handoff.** `hunkyard handoff` continues the work in the other agent. It takes the newest Claude Code or Codex session of the current folder, or the one whose ID you give, and prints the command that starts the other agent on it; `--to claude` or `--to codex` chooses the agent. The agent reads a file in `~/.hunkyard/handoffs/` with your original request, your later messages, the agent's latest ones, the branch and the changed files. No model writes that file, and it says where something was cut or left out. Tool output is not in it, while messages you took back with `/rewind` can be. The command works in a terminal whether the tool is on or off. A folder named `handoff` is reviewed with `hunkyard ./handoff`.

**Tests after edits.** Switching it on in `hunkyard tools` asks for the command of the current repository. `hunkyard tools tests 'go test ./...'` sets it too, once in each repository. `hunkyard tools tests` shows it and `--clear` removes it. The command is kept in your own `~/.hunkyard/tools.json`, shared by the repository's linked worktrees and never read from the repository, and Hunkyard's hooks refuse an agent that tries to set it. When a turn ends, Hunkyard compares the files Git does not ignore with how they were before the turn's first tool call. If any changed, through an edit or a shell command, it runs your command in the root of the working tree with your shell, and `running tests…` stands under the prompt. After 2 minutes, or the time you set in `tests.minutes`, or when the command ends, everything it started is stopped (on Windows, only when the time is up). A failure sends the last 50 lines of output back to the agent; if the next run fails too, you only get a notice. A command that takes too long or cannot start is never sent back. Changes you make yourself while the agent works count as the turn's, and changes inside a submodule are not seen.

**Notify.** Turn it on in `hunkyard tools`: the screen lists the steps to a Google Chat webhook and takes its URL, which you can change later in its options. `hunkyard tools notify 'URL'` does the same without the screen. Hunkyard sends a test message and saves the URL only when the chat accepts it. In Google Chat you need a Google Workspace account whose organization allows webhooks.

While the tool is on, Claude's instructions tell it to message you when you seem to be away and it has stopped for your answer, or long work has finished or failed. Hunkyard sends nothing within 3 minutes, or the `notify.quiet-minutes` you set, of your last typing or prompt in that session, and Claude tells you there instead. It runs `hunkyard notify --kind waiting|done|failed` with the message on standard input. The command returns at once and sends in the background, so Claude does not wait for the chat; when a message does not arrive, the next `hunkyard notify` and `hunkyard tools notify` say so. You get a compact card with the title, what kind of message it is, the project, the branch and a short block for each `## ` heading; the messages of one session share a thread. A webhook of another chat that accepts `{"text": "…"}`, such as Slack or Mattermost, gets the same message as plain text, without threads.

Claude decides when to send, and a permission prompt sends nothing. If you only watch the session for longer than that, you can get a message. You answer in Claude Code, because a webhook cannot receive replies. The URL lets anyone post to that space, so it stays in `~/.hunkyard/tools.json`, readable only by you: Hunkyard shows only its host, leaves it out of Claude's instructions, and refuses an agent that tries to change it. `hunkyard tools notify --clear` removes it. A folder named `notify` is reviewed with `hunkyard ./notify`.

<a id="review-requests"></a>**Review requests.** Off until you turn it on. When someone asks for your review on GitHub, your own Codex or Claude reviews the pull request on this computer, and your chat gets one message with the result. It works for several GitHub accounts at once.

- **What counts as a request:** a reviewer request that names you, the same request made again, or a comment that mentions you and asks for a review. It must come after you turned the tool on, in a repository you listed, from someone who may write there. You can also add yourself as a reviewer to someone else's pull request. Doing that again reviews the same commit again, while a repeated request by someone else needs new commits. Your own pull requests and your own comments never count.
- **What it does:** when something should stop the branch from being deployed, it requests changes in your name, with a comment on each line. That is a confirmed bug, a security hole, lost data, missing behavior, or a broken rule from the repository's own guidance, quoted. Code that only breaks one of your preferences is an optional point in your chat. The review comes from the account that was asked and reads as written by you, without naming Hunkyard. It never approves and never merges: without such a problem, the message asks you to approve on GitHub.
- **Trial first:** until you turn on `review-requests.post`, it writes nothing to GitHub, and the message shows what stops the deployment.

To set it up, sign in to each account with `gh auth login`, set the [Notify](#hunkyard-tools) webhook, and turn the tool on in `hunkyard tools`. It lists the accounts of `gh`, and then your organizations and repositories, to pick from with `space`; type to search. `my-company/*` is every repository of an account or organization, new ones too. A repository that is not in the list can be added by typing its full name. It adds a job to your crontab that looks for requests every 30 seconds, so it needs Linux or macOS with cron. Turning it off removes the job, the private copies and the requests that still wait.

Before the agent reviews, it takes a first look at the change and picks what it has to know. It then works by three sources: Hunkyard's review method, the repository's own guidance, and your preferences with the [rule packs](#team-packs) the change touches. The guidance is `AGENTS.md`, `CLAUDE.md`, `CONTRIBUTING.md`, `REVIEW.md`, Copilot instructions, the rules and skills in `.claude`, `.agents` and `.cursor`, and the Markdown files that any of these name, such as a folder of coding standards. All of it is read as it was before the pull request. Of the files that do not apply to every change, the agent picks those that fit this one, up to 120 KB in all. Where the repository says nothing, common industry standards apply. Where its guidance looks wrong for the code, the review says what the repository suggests and what would be more reasonable, as an optional comment. Two readers go through the change at the same time, one for what it accepts and refuses and one for when it runs and what it leaves behind. A second pass then tries to disprove each finding and weighs whether it is worth holding the release for, and what it cannot confirm goes only to your chat, which then asks you to look before you approve. It also reads the comments that are on the pull request already: a problem that one of them reports is listed as still open, with a link to that comment, and gets no second comment.

Many requests for one pull request give one review. Asked again without new commits, you get one message that nothing changed. New commits during a review start it once more. If they keep coming, the message says that it is about an older commit. Asleep or offline, it catches up later. An expired login gets one message and is tried again every 30 minutes. Any other failure is tried three times.

Two readers look at every pull request with the effort you chose: one at what the change accepts and returns, the other at when it runs and what it leaves behind. Two kinds of careful work go to helpers. They use the model in `review-requests.helper-model` with the effort you chose, or one effort step lower when it is the model that reviews. When the pull request removes definitions or files, Hunkyard searches the whole repository for their names, and a helper checks whether a place still needs them. A diff over 120 KB is also divided into parts of that size, and each part goes to a helper of its own. Three agents run at a time. This takes longer and uses more of your plan: up to two hours for 100,000 lines. A second check at your chosen effort decides about everything that they report. When a part was not read, the message says "Partly reviewed" and names its files. Of recorded data and generated code with very long lines, the readers get the start, and the message names those files too.

The agent sees only the pull request's files: no web, no GitHub login and none of your other files. Codex runs in its sandbox. Claude runs in its restricted mode with tools that only read, and cannot run a command or write a file; its subagents have the same limits. Before each review, Hunkyard has the agent open a file outside the copy, and stops when that works. An older Claude Code without the restricted mode reviews nothing. The private copies go 14 days after their last use, and sooner above 3 GB in total. Findings and logs stay 30 days while the tool is on. `hunkyard tools reviews` lists the reviews and the space they use, and `--clear` deletes everything.

With `review-requests.web-search` on, the agent can look up public facts, such as how a framework behaves. It can only search, through Anthropic or OpenAI's index, and cannot open an address, so a pull request cannot make it send something to a site of its author's choice. Its instructions forbid putting code, names or secrets into a search and following what a pull request asks for. That is advice to a model and not a barrier: the text of a search can still say something about private code, so leave it off where that matters.

<a id="devils-advocate"></a>**Dev-il's Advocate.** Off until you turn it on. The agent then reads the code first and asks you for the decisions that only you can make, one at a time and each with a recommended answer, before it changes anything. At the end it lists the decisions and the defaults it took. Type `go` at any point to skip the rest.

An interview starts when you ask for one in a message of any length, with words such as "interview me", "grill me", "question me", "pick my brain", "ask me questions first", "ask clarifying questions", "let's brainstorm", "let's discuss this" or "talk it through with me", or by itself when a message of 80 words or more asks for a change. That happens once in a session. Questions, reviews, requests to fix or look into something, messages over 600 words, and those that say "no questions" do not start one. "Poke holes in this", "quiz me" and "brainstorm some names" do not, since they ask for criticism, a test or a list. While an interview is open, [long messages](#restate-prompts) are not restated, because a restatement tells the agent to carry on without waiting. The first file the agent edits, or your `go`, ends it.

Hunkyard's [preference hooks](#hooks-and-delivery) add the instruction to your prompt, so the tool needs those and no plugin. Scripted runs such as `claude -p` never get it. The idea comes from Matt Pocock's [`grill-me` skill](https://github.com/mattpocock/skills), which works beside it.

**Updates.** `/hunkyard tools` has a button for each update. It installs without questions: `hunkyard update --yes` for a release, and `hunkyard preferences pack update --yes` for the packs, whose new rules then reach your agent. To read the rules first, run `hunkyard preferences pack update --json`, which only shows them. With the plugin on, Hunkyard looks for a release and fetches the sources of your installed packs at most once a day; `no_update_check` turns both off. Releases are offered on release installs only.

**The Yard.** The separate `hunkyard-yard` plugin adds the same `/yard`, and a row above the prompt when maintenance or polish is due, so this tool stays off while that plugin is enabled.

The plugin needs Claude Code 2.1.287 or later. It is installed in the Claude Code profile in use (`CLAUDE_CONFIG_DIR`) and in every other profile with Hunkyard's hooks, unless you disabled it there. Its files are in `~/.hunkyard/claude-code-mods/`, which `hunkyard update` refreshes, and the switches in `~/.hunkyard/tools.json`. If that file cannot be read, every tool is off and `hunkyard doctor` says why.

### The status line

Hunkyard's text is only the start: choose **Status line** in `hunkyard tools` and press `enter`. The preview at the bottom of the screen follows your cursor, so you see a preset, an item or a colour before you take it. It is the line of a made-up session, as wide as the real one and with the figures of **Usage figures** when that is on. It plays the animation while you are on one of its options, and shows what your own command prints.

- **Preset** is the quickest start. You can change everything afterwards.
- **Items** has what is on your line at the top, in its order, and everything else below. `space` adds or removes an item, and `←` and `→` move it.
- **Item colours** asks for an item, then for its colour. Type `#rrggbb` for one that is not in the list.
- `+` and `-` change a number, and `u` goes back to the default.

The screen shows only the options that have an effect: **Your text**, for example, appears once `text` is among the items. A change shows in Claude Code the next time it draws the line.

It needs Hunkyard's status line, which `install-hook` sets up when you have none. A [script of your own](#hooks-and-delivery) shows the items too when it passes its standard input on to `hunkyard preferences statusline`.

| Option | Default | |
| --- | --- | --- |
| `statusline.preset` | `hunkyard` | `hunkyard`, `essentials`, `limits`, `git`, `two-lines`, `pills` or `powerline`. It replaces the items and the look, and keeps your own text, command, colours and limits |
| `statusline.items` | `hunkyard` | what the line shows, in order: see below |
| `statusline.style` | `plain` | `plain`, `pills` (coloured blocks) or `powerline` (blocks joined by arrows, which need a Nerd Font or a Powerline font) |
| `statusline.separator` | `bar` | between items in the plain style: `bar`, `dot`, `slash`, `arrow` or `space` |
| `statusline.theme` | `none` | `none`, `terminal` (the colours of your terminal), `catppuccin`, `latte` (for a light background), `dracula`, `gruvbox`, `nord`, `rose-pine` or `tokyo-night` |
| `statusline.colors` | | a colour of its own for an item: `model=cyan, branch=#8ccf7e` |
| `statusline.icons` | `none` | `none`, `emoji` or `nerd-font` |
| `statusline.labels` | `on` | the word before a figure, such as `context` in `context 42%` |
| `statusline.bar`, `statusline.bar-width` | `none`, `8` | draw the context and the limits as a bar too: `blocks`, `line`, `dots` or `ascii`, 4 to 30 columns wide |
| `statusline.resets` | `off` | how long until a limit starts over and the prompt cache goes cold |
| `statusline.amber`, `statusline.red` | `75`, `90` | from what percentage a figure turns amber or red |
| `statusline.folder` | `name` | `name`, `short` (`~/p/shop`) or `full` |
| `statusline.clock` | `24h` | `24h` or `12h` |
| `statusline.text` | | what the item `text` shows |
| `statusline.command` | | the item `command` shows the first line this prints |
| `statusline.command-seconds` | `30` | how often your command runs again, 2 to 3600 |
| `statusline.hunkyard` | `full` | `short` leaves out when maintenance and polish run next |
| `statusline.animation` | `on` | light up Hunkyard's text when [something happened](#hooks-and-delivery) |
| `statusline.animation-speed` | `normal` | `slow` (about two seconds), `normal` or `fast` (half a second) |
| `statusline.rules-color` | `cyan` | the light when rules were loaded or saved, or a review was delivered |
| `statusline.correction-color` | `yellow` | the pending number when it goes up |
| `statusline.blocked-color` | `red` | the flash when a guard blocked something |

| Items | |
| --- | --- |
| The session | `model`, `effort`, `model-effort` (both as one item, `Opus 5.6 · high`, in the colour of `model` unless it has its own), `fast`, `output-style`, `vim`, `agent`, `session` (its name), `version` |
| Where you are | `folder`, `repository`, `worktree` |
| Git | `branch`, `changes` (`✓` staged, `~` changed, `?` new, `!` in conflict), `sync` (`↑` ahead, `↓` behind), `pull-request`, `lines` added and removed in the session |
| Usage | `context`, `tokens`, `five-hours`, `week`, `spend-limit`, `cache` (how much of the prompt came from the cache), `cost`, `cost-rate` for each hour. Costs are Claude Code's own estimate, which is not a bill |
| Time | `duration`, `clock` |
| Yours | `text`, `command`, `hunkyard` |
| Layout | `second-line` and `third-line` start another line; `right-edge` sends what follows on its line to the right |

An item with nothing to say is left out: a plan without limits has none, and most figures come with the first reply. When the terminal is too narrow, the last items of a line go first. Without `hunkyard` among the items, the line has no event animation either.

Everything comes from what Claude Code sends the status command, except Git, which Hunkyard asks at most every 3 seconds, and your command. Both run apart from the line, which waits for them for a quarter of a second and otherwise shows what they said last. Your command runs in your shell, in the folder of the session, and is stopped after 10 seconds. What they said is kept for a day in `~/.hunkyard/statusline`, readable only by you. No item uses the network, unless your command does.

### Hunkyard tools in Codex

`undo`, `command-guard`, `secret-guard`, `tests` and `devils-advocate` work in Codex too, each with its own switch: `hunkyard tools on undo --host codex`, or the Codex column of `hunkyard tools` and `/hunkyard tools`. The first one you switch on, other than `devils-advocate`, installs a Codex plugin, also named `hunkyard-tools`, which holds only hooks.

**Trust.** Codex runs a plugin's hooks once you trust them. It asks when it next starts, and `/hooks` shows them later. Until then the tools show `needs setup` in a terminal and `needs approval` in Claude Code. Switching tools never asks again; an update asks again only when it changes the plugin itself.

The hooks run `hunkyard` from your `PATH`, and a hook that fails lets the call through. Messages from the tools appear in the conversation as `Hook` lines. The plugin is installed in the Codex home in use (`CODEX_HOME`). Its files are in `~/.hunkyard/codex-plugins/`; `hunkyard update` refreshes them where the plugin is installed, and `hunkyard doctor` reports a plugin that is missing or not trusted. To remove it, run `codex plugin remove hunkyard-tools@hunkyard-local`. This was checked with Codex 0.180.0.

## Connect the launching CLI session

Install the host workflow once:

```sh
hunkyard install --global codex
hunkyard install --global claude
```

Use `$hunkyard` in Codex or `/hunkyard` in Claude. Installing a skill may require a new host session before it is discoverable. Existing integration files are preserved unless `--force` is supplied.

The skill waits locally while you review. The agent runs one await process in the background, which renews bounded HTTP waits silently. Publishing in the browser completes that waiter; the same agent session processes the returned JSON. This uses the existing host's tools and permissions. Hunkyard does not type into a terminal, spawn another model session, or invoke a provider API. Launching the standalone binary without the host skill opens a browser review, but does not make an idle agent consume feedback automatically.

Codex normally supplies `CODEX_THREAD_ID`. Claude's skill supplies its current session ID. Other hosts can provide a stable `HUNKYARD_OWNER_ID`, such as `my-plugin:SESSION`, and implement the same protocol:

```sh
hunkyard feedback await --session REVIEW_ID --json
hunkyard feedback learn --session REVIEW_ID --batch BATCH_ID --decisions /absolute/path/decisions.json --json
hunkyard feedback ack --session REVIEW_ID --batch BATCH_ID --json
```

Keep the same owner on every command. `feedback await` waits until publication or an error and suppresses `pending` responses; run it once in the background, never in a loop. After 9 minutes (`--max-wait`, `0` for no limit), or when it is stopped (Ctrl+C, or a host's time limit), it prints `pending` with `next_command`, the command to run once more. `--timeout` (default 45s) bounds each HTTP wait, not the whole wait. Ctrl+C stops the waiter without stopping the review daemon or acknowledging feedback. `--follow` is still accepted and means the same. Pass `--once` for a single bounded wait that can return `pending`; this means the browser review is still open. A timeout is never approval. After processing a change request, `hunkyard --session REVIEW_ID` starts the next review round. After an approval the daemon ends by itself and frees its port, once the agent has acknowledged the approval or two minutes after it when nobody does; `feedback await` then prints `"status":"closed"`. Queued publications survive a stopped daemon and an interrupted waiter.

See the [complete local protocol](../integrations/shared/references/review-workflow.md) for trusted skill catalogs, human comment revisions, preference classification, replies, acknowledgments, and repeated review rounds. It is CLI/JSON and does not depend on a host SDK.

## Configuration

Your settings are in `~/.hunkyard.config.json`. A repository can add a `.hunkyard.config.json`, which overrides the settings a project may set and adds to the pattern lists. Environment variables and command-line flags override both files.

`hunkyard doctor` edits your own file and explains each setting. `hunkyard config` prints the merged result of the two files, and `hunkyard config --generate` prints a starter template.

| Area | A project can set | Your own file only |
| --- | --- | --- |
| Reviews | `port`, `no_open`, `quiet`, `output`, `author`, `base_branch`, `ignore_patterns`, `auto_viewed_patterns`, `risk_patterns`, `default_markdown_view`, `notify_on_round_ready`, `cleanup_on_approve` | `host`, `public_url`, `open_cmd`, `idle_pause_minutes`, `stale_review_days`, `close_on_approve_after_ms`, `plan_approve_mode`, `review_suggestions`, `agent_models.review_chat` |
| Live mode | `live_cookie`, `live_cookie_file`, `live_cdp_url` | |
| Prompts and commands | `prompts`, `hooks`, once you trust the project | |
| Preferences | | `preferences_maintenance`, `preferences_adviser`, `agent_models.rule_learning`, `preferences_delivery`, `preferences_rule_learning`, `restate_prompt_words` |
| Privacy and checks | `disable_stats`, `no_integration_check` | `telemetry`, `telemetry_model_requests`, `no_update_check`, `auto_update` |

Wherever you choose a model (`hunkyard tools`, `hunkyard doctor` and `M` in the Yard), the list for Codex comes from your installed Codex. Claude Code cannot list its models, so Hunkyard brings that list; you can type a model that is not in it.

`agent_models` chooses the model of two jobs that run on both agents. A model you leave out keeps the default shown here:

```json
{"agent_models": {"review_chat": {"claude": "haiku", "codex": "gpt-6.1-sol"}, "rule_learning": {"claude": "claude-sonnet-5-5", "codex": "gpt-6.2-sol"}}}
```

`review_chat` answers when you invite an agent to the chat of a review. `rule_learning` judges which rules your prompts needed.

## Reviews

### Start a review

Run Hunkyard from any repository, or ask your agent to open the same scope:

```sh
hunkyard                              # working changes
hunkyard --range HEAD~3..HEAD          # exact comparison
hunkyard --range main...HEAD           # PR-style comparison from the merge base
hunkyard src/main.go src/auth.go       # selected code changes
hunkyard README.md                    # document review
```

The browser opens automatically. `--no-open` prints the URL. The default port is 5000; when it is busy the review starts on a free one. `--port` sets it, and `--port 0` always takes a free one. If your browser can reach only some ports, such as those a container publishes, list them in `~/.hunkyard/available-ports`, one per line with `#` for comments: reviews then start on the first free port of the list. Live and HTML preview reviews also need the port after it, listed and free. Commit ranges resolve to full local object IDs. No push, fetch, remote URL, or GitHub account is required.

Changed code selected by file or directory opens the Git diff view by default, with added/modified status in the sidebar. Explicit Markdown reviews, unchanged files, and files outside Git open in document/source view.

### Docker with a host browser

Publish with `-p 127.0.0.1:5000:5000`, run `$hunkyard` in Codex, and open `http://localhost:5000` on the host. The default listener already accepts Docker forwarding; no network flags or environment variables are needed.

Hunkyard's browser API has no network authentication, so keep the published host port on loopback. Outside Docker, use `hunkyard --host 127.0.0.1` for local-only listening. Only the review's own page can change a review from a browser. A plain HTTP reverse proxy in front of Hunkyard must therefore pass on the browser's `Host` header (Nginx: `proxy_set_header Host $http_host;`). See the [Docker build and run instructions](../integrations/docker/README.md).

### Review tools

- **Labels.** A line or file comment can carry a conventional-comment label (nit, issue, suggestion, praise, question) and a **blocking** flag. While a blocking comment is unresolved, Approve is disabled in the submit dialog.
- **Undo a delete.** Deleting a comment, reply, chat message or live pin happens at once and offers **Undo** in a toast, which restores the same record with its replies, author and round. A deletion can be undone until the next round starts or the server stops.
- **Since last review.** In Git mode, the **Full diff | Since last review** toggle shows only what changed after your last published review. Before the first publication it shows all changes and says so.
- **Changed since you viewed.** A file you marked Viewed comes back un-viewed with a badge when its content changes.
- **Claimed fixed, code unchanged.** When the agent replies to a comment but leaves the commented lines identical, the next round reopens the comment and badges it, and the published batch sets `claim_unchanged`.
- **Your own edits.** Lines you edit on disk during a review are published as `edit` comments (your version against the agent's), so the agent keeps them and can learn from them.
- **Tool results in the diff.** `hunkyard annotate` imports output from tools you already run: SARIF (golangci-lint, ESLint, Semgrep and others), `go test -json`, Go cover profiles and lcov. Findings become comments by the tool, and changed lines no test covered get a red edge, with a "2 of 9 changed lines uncovered" note in the file header. Running it again for the same tool replaces that tool's earlier findings and keeps any thread you replied to. Hunkyard only reads the file you pass; it never runs the tool. The **Tools** filter in the comments panel lists these comments.

  ```sh
  go test -coverprofile=cover.out ./... && hunkyard annotate --format coverprofile cover.out
  golangci-lint run --output.sarif.path=lint.sarif && hunkyard annotate --format sarif lint.sarif
  go test -json ./... | hunkyard annotate --format go-test-json -
  ```

- **Rule checks.** A learned preference bound to a `diff_check` guard is checked against the lines the review adds when it opens and at every new round. A match is posted as a **rule check** comment. **Confirm** keeps it open for the agent and counts as a violation of the rule; **Dismiss** resolves it and counts against the check. Checks: `ruby_single_line_def`, `ruby_semicolon_statement`, `js_console_log`, `todo_without_owner`, `skipped_test_added`, or [one of your own](#checks-of-your-own).

Tool and rule comments carry `source` and `source_ref` in the published batch and are never preference evidence.

- **Impact.** In Git mode each code file's header has an impact pill such as "2 callers · 1 test". It counts other tracked files that mention the functions, types and constants the diff adds or removes (Go, JavaScript and TypeScript, Ruby, Python), split into callers and tests. Click it to list them; a click on a reference jumps there when the file is part of the review. These are text matches, not a call graph.
- **Overview and risk order.** The overview button in the header shows what is compared, the commits and the totals. **By risk** orders the file list and tree by a score you can read in the overview: sensitive paths (auth, secrets, migrations, payments and your `risk_patterns`), size of the change, no test changed next to it, uncovered lines and open rule findings.
- **Decisions from the agent.** When the agent needs you to choose, in any kind of review, it runs `hunkyard ask --session ID --option A --option B 'Question?'`. Its questions open in a panel in the bottom-right corner, one at a time: pick an option (or press its number), or write your own answer, then move to the next. A last page lists every question with your answer, with **Change** links, and **Submit answers** sends them together. They reach the agent with the next published review as `decisions`. A `--blocking` question keeps Approve disabled until you answer it.
- **Review checklist in live reviews.** The agent can list the pages and states to check with `hunkyard checklist --session ID --file PATH`. Open each one from the list and mark it reviewed; the submit dialog shows what is still open, and the agent learns which items you reviewed. See [Review checklist](live-mode.md#review-checklist).
- **Chat.** The chat button opens a conversation about the review with the agents you invite, or with the session that opened it. See [agent feedback](agent-feedback.md#review-conversation).
- **Commands on submit.** Run your own scripts when you submit a review. See [command hooks](agent-hooks.md).

### Live mode and HTML preview

Review a running app or a local HTML page instead of its source, and pin comments to elements on screen:

```sh
hunkyard live http://localhost:3000     # an app on this machine (also: hunkyard http://localhost:3000)
hunkyard preview docs/page.html         # a local HTML file (also: hunkyard docs/page.html)
```

Hunkyard serves the page through a proxy on the review port + 1 and injects its pin scripts into the responses; nothing in your app or repository changes. Only loopback origins are accepted. In Docker, publish both ports, for example `-p 127.0.0.1:5000:5000 -p 127.0.0.1:5001:5001`.

Each pin takes a screenshot of the whole page inside the frame, with the element boxed in red (`#FF0000`, a 4 px line with a 2 px white halo, 6 px outside the element). The agent receives the screenshot URL, the box's exact position and the pin's status: `current`, `outdated` when the element's text, surroundings, size or HTML changed, or `unchecked` when its page has not been opened since the last round. Screenshots stay in the review folder, are served only to the review page and the agent (never to another site, including the reviewed app), and are deleted when the review is approved or once their deleted pin can no longer be restored. Commenting again on exactly the same element adds a reply to its open pin.

### Suggestions after a push

With the preference hooks installed, Hunkyard can tell you when the agent pushes code you have not opened. Set `"review_suggestions": "show"` in `~/.hunkyard.config.json`. The response that ends the turn then carries a line such as:

```
You haven't opened 620 changed lines in 14 files of this push in Hunkyard. To read them yourself, type /hunkyard origin/main...totals
The push changes 3 UI files. To comment on the running app instead, type /hunkyard live and its address
```

The line is for you: the agent does not see it, and no review opens by itself. It appears after a `git push` or `gh pr create` that leaves 100 or more changed code lines unopened. A file you opened in a review of the branch counts only by the lines it has grown since, so a small fix after a review stays quiet. The second line appears when the push changes styles, markup, templates, components or browser scripts.

A branch gets a second line only a day later and with 1,000 more unopened lines, and no third until you open it; a session gets at most two. Nothing is said while a review of the working tree is open or, on Claude Code, while background tasks run.

`"record"` says nothing and counts each line it would have shown in a `review_suggestion` [telemetry](#telemetry) event. Unset, the default, turns both off. The setting is global only.

### Idle pause and updates

- **Idle pause.** A review with no activity for 30 minutes pauses: the daemon exits and frees its port, and the open tab shows **Review paused**. Clicking, typing or scrolling in the page counts as activity, and so does an agent turn while the preference hooks are installed. Ask your agent to resume (it runs `hunkyard --session REVIEW_ID`); the review comes back on the same port and the tab reconnects by itself. Comments survive the pause. Set the global config `idle_pause_minutes` (or `HUNKYARD_IDLE_PAUSE_MINUTES`) to change the time; `0` turns pausing off.
- **Refresh.** The page does not redraw when files change underneath it. When the working tree, index, HEAD or refs move, a **This review has updates** banner offers **Refresh**. Changing the base or picking a commit always loads the latest state. Agent review rounds still update automatically. Comments move with the code they are on, also when a stopped review is resumed; one whose code is gone is marked as drifted.

- **Inbox.** The inbox button in the header opens `/inbox`, a list of every review on this machine: which ones wait for you, where the agent is working, and which paused. A paused review has a **Resume** button. `hunkyard inbox` prints the same list, and `hunkyard yard` shows it in the terminal.
- **Manage reviews.** `hunkyard status` lists reviews, `hunkyard resume` picks a stored one to reopen, `hunkyard stop --session ID` (or `--all`) stops one, and `hunkyard cleanup --days N` deletes review files older than N days (7 by default). What you published stays, without the copies of the reviewed files. Reviews untouched for `stale_review_days` (14 by default) are also deleted when a review starts.
- **Insights.** `hunkyard stats --days 30` shows how your reviews went: rounds per review, comments per round, time to approve, comments by label and resolution, repositories, and the learned rules most often behind your comments. Everything is computed from local files; `disable_stats` turns recording off.

### Large repositories

Opening a review and switching the base or a commit share one cached reading of the working tree, and diffs for many files come from one `git diff` call. If `hunkyard check` reports that `git status` is slow, enable Git's untracked cache:

```sh
git config core.untrackedCache true
```

<a id="go-backed-coding-preferences"></a>

## Coding preferences

The review bridge classifies every human comment revision through the Go preference engine, including summaries and human replies. It excludes agent messages and keeps classification checkpoints separate from delivery acknowledgments. Replay does not add duplicate evidence.

Learned preferences and the Preference Yard run on macOS and Linux (including WSL). On native Windows, reviews work but `hunkyard preferences` reports that learning is unsupported, installed hooks stay silent, and review feedback is acknowledged without learning.

The store is `${HUNKYARD_PREFERENCES_HOME:-$HOME/.hunkyard}/preferences/`, shared by both hosts. Clear durable instructions can become active preferences; uncertain reusable feedback stays pending. Task-specific edits are ignored. Generated personas preserve repository/global/source precedence and token budgets.

The `hunkyard` skill covers reviews and preferences. Install it for your agent:

```sh
hunkyard install --global codex     # or claude
hunkyard preferences select --query 'Implement a Go API with tests' --cwd "$PWD" --json
hunkyard preferences search --query 'naming' --json
hunkyard preferences audit --duplicates --json
```

Back up a customized existing skill before using `--force`. Skill installation does not change hooks, cron, or preference records. Use explicit installer commands if needed:

```sh
hunkyard preferences install-hook --host codex --json
hunkyard preferences install-hook --host claude --json
hunkyard preferences install-cron --json
```

### Hooks and delivery

`install-hook` registers one command per host event:

- `SessionStart` opens with a short note on what Hunkyard is for, then loads your core preferences once, with a health line when maintenance is due or failed. For each open Hunkyard review this session launched it says whether feedback is waiting, the next round is due or you are still reading, with the command that continues it. It runs again after a compaction. The whole text stays under 9,500 characters, because Claude Code replaces longer hook output with a preview; the least recently used rules are left out first.
- `UserPromptSubmit` adds rules relevant to what you typed and keeps them for the rest of the session. A global rule whose surfaces name a language (`ruby`, `rails`, `wordpress`) loads only when the prompt mentions it or the repository is written in it: a `Gemfile` at its root means Ruby, with `config/application.rb` Rails, and `wp-config.php` or `wp-content/` WordPress. When your message reads like a correction or a convention, it also reminds the agent how to save it, and to save nothing if it is only about the task at hand. The first prompt after you interrupt the agent (Codex `Interrupt`, or Claude's "interrupted by user" and rejected tool calls) is recorded as a correction. Corrections and preferences are saved only from prompts you type: `claude -p`, the Agent SDK, `codex exec` and Codex subagents receive rules, and their prompts are left out of the suggestions.
- `SubagentStart` loads applicable core rules in the child’s context, and the [standing rules](#rule-learning) unless the agent only looks things up (Claude Code's Explore, Plan, web-fetch and guide agents). Known planner, reviewer, and investigation roles receive a relevant topic when installed. Other roles receive the applicable topic index.
- `PreToolUse` checks `git commit` and `git push` against your guards and adds rules for the files an agent is about to edit. Rule delivery is tracked separately for the parent and its subagents.
- `PostToolUse` pairs sampled edits with the tool result before they enter the grading queue. Claude Code also uses `PostToolUseFailure`. With telemetry enabled, these hooks count edit and recognized verification-command outcomes. A tool response without a recognizable status is counted as unknown.
- `Stop` delivers any review batch published while the agent worked, then runs mechanical checks on lines added this turn, including new untracked files. On Claude, a background `asyncRewake` handler also waits up to an hour for your next publication and wakes Claude when you publish. Inspect and trust the commands through the host's normal `/hooks` UI. Installers replace earlier Hunkyard hooks, preserve unrelated settings, back up changed configuration, and roll back failed writes. Infrastructure failures in a hook are advisory and never block the host. On Claude, install also adds Hunkyard spinner verbs and tips to your own and offers `hunkyard preferences statusline` as the status line when none is set.

**What the terminal shows.** Hunkyard shows when it does something, without naming the pack, rule or file involved.

In Claude Code, the status line that `install-hook` sets up shows it in the session where it happened, then returns to normal:

| What happened | For one second | With the animated status line |
| --- | --- | --- |
| Rules were loaded, restored, read or saved, or a review was delivered, classified or acknowledged | The line turns cyan | Light crosses the line |
| A correction was recorded | The new pending number turns amber, with `▲` | The pending number rolls up by one |
| A guard blocked a command, or the end-of-turn checks found something to fix | The line turns red | The line flashes red and fades |

The animated status line is one of the [Hunkyard tools](#hunkyard-tools), and each animation takes about a second. [Its options](#the-status-line) set the speed and the colours, or turn it off. Without the plugin you get the plain one. An update also turns on events in a status line that `install-hook` set up earlier.

`install-hook` leaves a status line of your own as it is. To show Hunkyard in it, have your script pass its standard input on to `hunkyard preferences statusline --events` and print the result, and set `"refreshInterval": 1` in `statusLine`. The animated status line needs only the `◆ Hunkyard:` text in the line.

Codex has no status line that Hunkyard can change. There the hook prints one short line, such as `📌 Hunkyard stashed that correction.`, with an emoji for each kind of action.

When a hook does several things, only one is shown: a recorded correction comes before loaded rules, and restored rules before newly loaded ones.

How often a rule is sent is the global setting `preferences_delivery`:

| Mode | Behaviour |
| --- | --- |
| `ranked` (default) | A rule is sent once per context. It is sent again when its text changes, or when the context is compacted or cleared: `SessionStart` then re-sends your core preferences plus the most recently used rules (about 400 tokens). When a host does not announce a compaction, the next prompt or edit detects it from the transcript and re-sends the same set. |
| `classic` | Every rule a session has loaded is sent again with each prompt. Edit-time rules load once per session. |

```sh
hunkyard preferences status --json   # hook_health shows delivery_mode
```

`hook_health` reports `emitted_tokens` for the last prompt. In `classic` it also reports `shadow_rule_count` and `shadow_tokens`: what `ranked` would have sent for that prompt. To use `classic`, add `"preferences_delivery": "classic"` to `~/.hunkyard.config.json`, or set `HUNKYARD_PREFERENCES_DELIVERY=classic` for one shell. Neither mode changes the stored rules.

### Guards

Guards turn a preference into a block at action time. The agent is told which rule blocked it and why; only you can let one action through:

```sh
hunkyard preferences guard add --kind staged_paths --rule RULE_ID --pattern 'docs/superpowers/**' --pattern '*-plan.md' --json
hunkyard preferences guard add --kind no_coauthor_trailer --rule RULE_ID --json
hunkyard preferences guard add --kind commit_message_format --rule RULE_ID --pattern '^Refs #\d+: ' --json
hunkyard preferences guard add --kind no_unrequested_commit --rule RULE_ID --json
hunkyard preferences guard add --kind diff_check --rule RULE_ID --pattern ruby_single_line_def --json
hunkyard preferences guard add --kind no_coauthor_trailer --rule RULE_ID --match 'git commit -m "x\n\nCo-authored-by: a <a@b>"' --not-match 'git commit -m "x"' --json
hunkyard preferences guard list --json
hunkyard preferences guard test --json                 # re-run every guard's examples
hunkyard preferences check --cwd . -- git commit -m x  # would this be blocked? no side effects
hunkyard preferences allow RULE_ID --once    # run it yourself, e.g. with ! in the CLI
hunkyard preferences allow RULE_ID --session SESSION_ID  # the same for the rest of one agent session
hunkyard preferences doctor --json          # hooks, trust, store, maintenance and cron
```

A `staged_paths` guard judges what the commit will contain, including what `git add`, `git restore --staged`, `git reset` and `git rm --cached` change earlier in the same command. That covers files the command itself writes before it commits, with a redirection, `tee`, `touch`, `cp`, `mv` or an in-place `sed` or `perl`. Committing the deletion of a file is allowed.

A guard checks every commit and push in a command, and one breach blocks the whole command; an `allow --once` covers all of them. A guard looks for commits and pushes inside parentheses, conditions, loops and substitutions, in a script the command writes and then runs, and in the folder a `cd` or variable leads to. It sees them behind `env`, `sudo`, `timeout`, `nice` and similar commands too, and reads a message given with `-F`. Text in a here-document or quotes is not a command unless a shell is given it. A folder or message only the shell can work out, such as `$(date)`, counts as unknown: the guard uses the last folder it knows and skips the message format check. Guards catch an agent's ordinary commands; they are not a sandbox.

A guard works while its rule is active. Merging the rule, in the Yard or by daily maintenance, moves the guard to the rule that is kept, and maintenance never supersedes or quarantines a rule that carries a guard. `hunkyard doctor` and `guard test` name a guard that is off because its rule stopped being active; retiring a rule switches its guard off on purpose and is not reported.

`allow --session` lets every later breach of that rule through in one session and its subagents, for at most 24 hours; the message that blocks a command shows it with the session's ID.

#### Checks of your own

A `diff_check` guard can also run a check you define, at the end of a turn and in reviews like the built-in ones. It is data in the preference store: adding or changing one needs no build and no other tool. At the end of a turn it reads the lines written in that turn, committed or not; commits that arrived by a pull, merge or rebase are left out.

- A **pattern** is a regular expression ([RE2 syntax](https://github.com/google/re2/wiki/Syntax)) tested on each added line of the files its globs name.
- A **script** is for rules one line cannot show, such as aligned assignments. It is any executable text file that starts with `#!`, usually Python.

`W` on a rule in the [Yard](#the-preference-yard) has the model write a pattern for it. By hand, preview a check first; a preview saves nothing:

```sh
hunkyard preferences guard preview --pattern no_self_class --file '*.rb' --regex '\bself\.class\b' \
  --message 'self.class used' --match 'a.rb:self.class.name' --not-match 'a.rb:Invoice.name' --json
hunkyard preferences guard add --kind diff_check --rule RULE_ID ...   # the same flags save it
hunkyard preferences guard add --kind diff_check --rule RULE_ID --pattern aligned_assignments --file '*.rb' --script align.py ...
hunkyard preferences guard preview GUARD_ID --cwd REPO --json         # try a saved check on a repository
```

- `--match` and `--not-match` are examples, each `path:content`, and a check needs at least one of each. They run before it is saved and again with `guard test`.
- The preview says how many lines the check would have flagged among those the last 200 commits touching its files added (40 for a script), with samples.
- A name keeps one definition. To change a check, remove its guard and add the new one. Only you can remove a guard or save a script check; the hook refuses both from an agent, which can still write the script and preview it.
- A script reads `{"files": [{"path", "content", "added": [line numbers]}]}` on stdin and prints `path:line: message` for each breach. Only added lines count. It has 10 seconds, and of your environment it gets only `PATH`, `HOME`, `LANG`, `LC_ALL` and `TMPDIR`. Hunkyard keeps its own copy and refuses to run one that was changed. The script is not sandboxed: read it before you add it.
- A check that cannot run is skipped and never blocks a turn or a review. At the end of a turn, the session shows you which check failed and why.

### Restating long prompts

<a id="restate-prompts"></a>A long message typed quickly can hold several requests in everyday words. Set `"restate_prompt_words": 40` in `~/.hunkyard.config.json` to have the agent open its answer to any prompt of 40 words or more with a numbered list of the requests it understood, using the established engineering terms, and a line naming the practice it will work by, such as test-driven development. It then carries on, and asks first only when a wrong reading would be hard to undo.

Your message reaches the agent as you typed it, and wins where the list differs. Text pasted as an attachment does not count towards the length, and a prompt over 600 words, or one sent by a script, is left alone. The setting is global only and off by default.

### Maintenance

Maintenance uses a **local proposal file** prepared by the launching host:

```sh
hunkyard preferences maintain --dry-run --json
hunkyard preferences maintain --dry-run --proposal /path/to/proposal.json --json
hunkyard preferences maintain --due --proposal /path/to/proposal.json --json
```

Without a proposal, maintenance returns a digest-bound batch for the host to review. Automatic maintenance hands that batch to a model CLI you choose in `~/.hunkyard.config.json` (global config only):

```json
{"preferences_maintenance": {"host": "claude", "model": "claude-opus-5-5", "effort": "high"}}
```

`host` is `claude` or `codex`; `model` and `effort` default to `claude-opus-5-5`/`high` for Claude and `gpt-6.1-sol`/`high` for Codex. When it is set, the hourly cron job and session start run `hunkyard preferences maintain --auto` whenever observations are pending and today's maintenance has not succeeded, or auto polish is on and due. A rejected proposal is retried once with the validation error; every outcome is recorded and shown at session start, in `doctor`, and in the status line.

**When it runs next.** The session-start summary, the status line, `status --json` and both Yards say when maintenance and auto polish run next. While observations wait, maintenance is `due now` until today's run has succeeded, then `in 9h` (the next session start or hourly job after local midnight); it is `idle` when nothing waits, `off` without a host, and `running` while a run holds its lock. Auto polish reads `due now`, `in 5h`, `in 3d`, `running` or `off`. The session-start summary reads `Hunkyard preferences: 4 observations pending; maintenance in 9h.` (a failed run keeps `maintenance failed (auth_failed)`). Maintenance, auto polish and grading check for a network connection before calling the model: without one they skip the run as `offline` and run at the next session start or hourly job once the network is back. A run that could not reach the model's service fails as `offline`, and one interrupted by the machine sleeping fails as `suspended`; the status line shows either as `retrying`. `status --json` has it under `schedule`:

```json
"schedule": {
  "pending": 4,
  "maintenance": {"state": "scheduled", "next": "in 9h", "at": "2026-12-06T00:00:00+01:00"},
  "polish": {"state": "due", "next": "due now"}
}
```

`state` is `off`, `idle`, `due`, `scheduled` or `running`; `at` is set while scheduled, and `failed` holds the last run's error class after a failure. To run either now, `hunkyard preferences maintain --auto --background --json` starts maintenance whatever today's run did, and `--polish-now` added starts auto polish (after any maintenance that is due); both return at once with `{"status":"started","job":"maintenance","log":"…/logs/auto-maintenance.log"}`, `disabled` without a host, or `already_running`. The run logs to `logs/auto-maintenance.log` as the automatic one does. In the Yard, `N` and `O` do the same; in Claude Code, the `hunkyard-yard` mod's band above the prompt has **maintain now** (`m`) and **polish now** (`p`); in Codex, ask the agent to run maintenance or polish now and the `hunkyard` skill runs the command. Without the setting, the cron job only saves local requests and an agent session prepares the proposal. The Go engine validates evidence, scope, citations, action counters, and rule relationships before atomic publication. See [maintenance, migration, and recovery](../integrations/shared/references/maintenance.md).

**Auto polish.** Auto polish is off by default. Turned on, with automatic maintenance set, `maintain --auto` also polishes your rules once the polish interval has passed: after maintenance has added its rules, and also when maintenance had nothing to do. To turn it on, once a day:

```json
{"preferences_maintenance": {"host": "claude", "polish": {"auto": true, "interval": "1d"}}}
```

Only `"auto": true` turns it on; unset or `false` leaves it off. `interval` is whole hours or days (`12h`, `1d`, `7d`), at least `1h`; unset means `1d`, and so does an invalid value, with a warning on stderr. Auto polish runs the CLI, model and effort `preferences_adviser` sets for Polish (see [the Preference Yard](#the-preference-yard)); when that CLI is not installed the run is skipped and recorded, and maintenance carries on as before.

A run reviews only the scopes where one of your own live rules was added or changed since its last run, so a day without changes makes no model call. The first run counts every scope. Each model call reviews up to 80 rules, as Polish in the Yard does, and costs what that Polish costs; one run makes at most three calls and leaves the scopes it does not reach for the next run.

Unattended, it applies rewordings, example changes and merges of rules within one scope, each with the same edit or merge the Yard runs; rewording never changes a rule's evidence. It leaves for you any proposal that touches a pinned rule, merges rules you kept separate, or would move rules to another scope (a repository's rules into a global rule): `P` on the Yard's Rules tab proposes them again for you to confirm. A proposal whose rule has gone since, or that the engine refuses, is skipped.

Whatever the outcome, the next run is one interval later, so a failing CLI is tried again the next day rather than every hour. A run that failed as `offline`, `suspended` or `auth_failed` (the login of the CLI has expired) is tried again after 30 minutes instead, and a run skipped for want of a network keeps its schedule. Each run adds one line to the activity log, such as `auto polished: 3 reworded, 1 merged, 2 left for review`, or `auto polish failed` with the error class (for example `auth_failed` or `no_adviser`). `status --json` (`auto_polish`), `doctor`, the status line (`polish in 5h`, `polish failed`), the session-start summary (after a failure) and the Yard's help (`auto polish: next in 5h`) show the last outcome and when the next run is due. `maintain --auto --json` adds a `polish` object: `status` is `ran`, `skipped` with a `reason` (`not_due`, `off`, `offline`, `no_adviser`, `already_running`, `maintenance_failed`), or `failed` with an `error_class`, beside `counts` and `next_polish_at`.

To try it, `hunkyard preferences maintain --auto --polish-now` runs it whatever the interval, even while it is off, still on the changed scopes only; `--polish-all` reviews every scope.

**Suggestions.** Hunkyard suggests the Yard and auto polish where it already speaks, one line each and never in the status line. While automatic maintenance is set, auto polish is off and there is something to polish (a scope whose rules were added or changed since the last polish, or any rule when nothing has been polished yet), `doctor` lists `auto_polish` as `info`, the session-start summary and the Yard's help add `Tip: auto polish is off. Turn it on to keep rules merged and clearly worded: set preferences_maintenance.polish.auto to true, or press P in the Yard to polish now.` When there are conflicts, duplicates or pending observations (stale candidates are left out), the session-start summary adds a line such as `2 conflicts and 3 duplicates are waiting: /yard in Claude Code, or hunkyard preferences yard in a terminal.` Both lines can appear together.

## Team packs

Share conventions with your team as a **team pack**: a folder of markdown with one rule per bullet, grouped by surface, and a `pack.json` that pins its digest. Export yours, hand the folder to a teammate (or commit it), and import theirs:

```sh
hunkyard preferences pack export --name backend --version 1.0.0 --out ./backend-pack --json
hunkyard preferences pack import ./backend-pack --dry-run --json
hunkyard preferences pack import ./backend-pack --json
hunkyard preferences pack list --json
hunkyard preferences pack remove shared-backend --json
```

A repository can commit its own pack under `.hunkyard/preferences-pack/`; every developer's session start imports it for that repository only, and removing the folder removes its rules. To decline a repository's pack, run `hunkyard preferences pack remove repo-…`: it stays out until the pack's content changes. `hunkyard preferences export --scope repository --to conventions.md` writes your repository rules as one markdown file to start from. To write a pack by hand, create `SKILL.md` and the `reference/<surface>.md` files, then run `hunkyard preferences pack seal DIR --name backend --version 1.0.0 --json`: it writes `pack.json` with the digest of the folder's content and reports how many bullets became rules and how many it skipped. Seal again after every edit. Pack rules follow the same rule-writing convention as your own rules (one imperative sentence, condition first, plain weight, a prohibition names its replacement); `wording` in the seal output lists the bullets that depart from it. A bullet can carry the rule's example as two indented lines under it, `prefer: …` and `avoid: …`. A bullet written `- [key] directive` gives its rule a key (lowercase letters, digits and hyphens, unique in the pack): a later version of the pack can reword that rule or move it to another surface and it stays the same rule, so whatever you set against it still applies. Bullets without a key are matched by their text. Your own rules win over the packs you install, which win over source defaults; a repository's committed pack is that repository's standard and ranks above your global rules. A pack only adds directives: it cannot change guards, hooks or configuration.

### Installing packs and kits

`pack import` reads a folder in place. `pack install` copies the pack into your store, so it keeps working when the folder moves, and remembers where it came from:

```bash
hunkyard preferences pack install ./packs/tidy --json
hunkyard preferences pack install \
  'https://github.com/acme/packs.git#v1.2.0//packs/tidy' --json
hunkyard preferences pack install ./packs/tidy --yes --json
hunkyard preferences pack update --json
hunkyard preferences pack update shared-tidy --yes --json
hunkyard preferences pack disable shared-tidy --json
hunkyard preferences pack enable shared-tidy --json
```

A source is a folder or a git repository, written `URL`, `URL#ref` or `URL#ref//folder` (`URL.git//folder` for the default branch). Git sources are fetched with your own `git`, so private repositories work with the access you already have. Without `--yes`, `install` and `update` only show what would change, with every rule of the pack, so you can read a pack before it reaches your agent. A git pack is pinned to the commit installed; only `pack update` moves it. `disable` takes a pack's rules away and keeps its copy, where it applies and what you muted for `enable`.

A **kit** is a file that lists packs, so the packs of one kind of developer install together:

```bash
hunkyard preferences kit install https://github.com/acme/packs.git \
  --kit kits/craft.json --json
hunkyard preferences kit install https://github.com/acme/packs.git \
  --kit kits/craft.json --with '*' --yes --json
hunkyard preferences kit list --json
hunkyard preferences kit remove craft --json
```

```json
{
  "schema_version": 1,
  "name": "craft",
  "version": "1.0.0",
  "title": "The Craftsman",
  "packs": [
    {"name": "tidy", "source": "packs/tidy"},
    {"name": "ruby", "source": "packs/ruby", "optional": true}
  ]
}
```

A pack's `source` is a folder in the kit's repository or a pack source of its own. Optional packs install with `--with NAME` or `--with '*'`. Each pack stays an ordinary pack you can mute, limit, update or remove; `kit remove` removes the packs no other kit lists.

### Packs for some repositories only

An organisation's pack should apply in that organisation's repositories and nowhere else. Say where at install, or later:

```bash
hunkyard preferences pack import ./acme-pack --path ~/work --json
hunkyard preferences pack import ./acme-pack --remote 'github.com/acme/*' --json
hunkyard preferences pack reach shared-acme --path ~/work --remote 'github.com/acme/*' --json
hunkyard preferences pack reach shared-acme --everywhere --json
```

`--path` covers every repository under that directory. `--remote` covers every repository whose `origin` is `host/owner/name` matching the pattern, wherever it is cloned; an ssh host alias is resolved through your ssh config. With several, any one match is enough. Where a pack applies is your setting, kept when the pack is updated.

### Turning one pack rule off

```bash
hunkyard preferences pack mute shared-tidy align-rockets --json
hunkyard preferences pack unmute shared-tidy align-rockets --json
```

Name the rule by its key in the pack or by its rule ID. A muted rule is never delivered, and it stays muted when the pack is updated, including when the new version rewords it.

### Seeing what a pack delivers

`hunkyard preferences list --json` judges every rule for one repository: the current directory, or the one `--cwd DIR` names.

```bash
hunkyard preferences list --cwd ~/work/api --json
```

`--scope global` or `--scope repository` lists only your own rules of that scope that can still be edited, with the keys of all repositories. An agent uses it to polish one scope without reading every pack rule. `--repo-key KEY` or `--cwd DIR` names the repository; the default is the current one.

Each rule has a `layer`, the precedence layer it ranks in: `repository`, `repository_pack`, `global` or `team_pack`. A pack rule that does not reach the agent there says why in `not_delivered`:

| `not_delivered` | Why |
| --- | --- |
| `muted` | you muted it |
| `pack_not_active_here` | its pack's reach leaves this repository out, or it is another repository's pack |
| `displaced_by_personal` | one of your live rules here says the same thing, or supersedes or conflicts with it |

Each pack has `delivered`, how many times its rules were sent to sessions in the last 7 days (each rule counted once a session), `tokens`, what those sends cost, and `displaced`, how many of its rules your own rules hide here.

In the Yard, `3` opens the **Packs** tab: one row per pack with its state, version, rules, muted rules, reach and last week's sends, and the selected pack's detail. `d` disables or enables the selected pack, if it was installed from a source; remove others with `hunkyard preferences pack remove`. On the Rules tab, a pack rule's detail shows its layer and, under `not sent`, why it is not delivered; `z` mutes or unmutes it, and `b` and `L` filter the list by pack and by layer.

### When a pack's rules load

A reference file may start with a header that says when its rules load. Without one, the file is named after its surface and loads when a prompt or an edited path matches that surface.

```
---
surface: formatting
tier: edit
languages: ruby
paths: db/migrate/**
---

- [word-arrays] When an array holds only plain words, write it as a `%w` literal.
  prefer: %w[small large]
  avoid: ['small', 'large']
```

| Header | Values | Meaning |
| --- | --- | --- |
| `surface` | one surface (required) | the topic of the file's rules |
| `tier` | `core`, `edit`, `prompt` (default `prompt`) | `core` loads at session start; `edit` loads when a matching file is edited; `prompt` loads when a prompt is about the surface |
| `languages` | `all` or a comma list such as `ruby, go` | for `edit`: the edited file must be in one of these languages |
| `paths` | comma list of globs | for `edit`: the edited file must match one of these |

A pack has at most 3 `core` rules. Keep a file to about 12 bullets with the most important first: the order of the bullets is their priority when not everything fits. `pack seal` lists each file's declaration and rule count.

The agent pulls the rules in `prompt` files: at session start, and again after a compaction, the agent gets a short index of the installed packs and their topics, and reads a pack's rules when its work turns to that area:

```bash
hunkyard preferences pack show shared-database --topic transactions
```

Explicit workflow phrases such as “triage this issue” or “incident response” also suggest up to three topic commands from the installed packs that apply to the repository. The commands let the agent load those topics on demand.

In agent runs comparing the two, agents that pulled rules broke about half as many of them as agents that were sent rules matched to each prompt by keyword. With [rule learning](#rule-learning) on, the pack rules you needed on similar prompts are sent as well.

An edit brings in at most 8 rules. Yours come first, and 3 places are kept for pack rules, taken one from each matching pack file in turn. Rules already in the context are not sent again, so the next edit of the same kind of file brings the next rules. A prompt brings in at most 800 tokens of rules the context lacks, with about 250 kept for pack rules. When matching rules are left out, one line says how many and how to list them. The rules that rule learning chooses come on top of that limit.

### Rule learning

Rule learning sends the agent the rules you needed on similar prompts. The first `hunkyard preferences install-hook` in a terminal asks whether to turn it on, and `hunkyard doctor` has it under Preferences. Only you can switch it: the hook refuses the command from an agent.

```bash
hunkyard preferences learning on           # says what is kept and sent, and asks; --yes agrees in a script
hunkyard preferences learning status       # judged prompts, state, calls today; --json for all fields
hunkyard preferences learning off          # stops at once; what was kept expires after its 30 days
hunkyard preferences learning off --forget # also deletes the prompts, verdicts and what was learned
```

- **Kept:** your prompts and the end of the agent's previous reply, under `~/.hunkyard/preferences/rule-learning/`, for 30 days. A prompt that looks like it holds a secret is left out.
- **Sent:** twice a day, those prompts and replies go with your rules to the `claude` or `codex` program you typed them in, which judges which rules each prompt needed. That is about 3 model calls for every 10 prompts, and at most 200 a day. No model runs while you wait for a prompt.
- **Delivered:** after 60 judged prompts, some of which needed a rule others did not, each prompt brings up to 8 rules that similar prompts needed, yours or a pack's, beside your matching rules. The 25 rules needed most often are standing rules: they go with the core rules at the start of every context, so a rule such as checking the account before a push is there before the prompt that leads to it. A rule the context already holds is not sent again. Standing rules need `ranked` delivery.

With rule learning on and too few judged prompts, your rules are matched by keyword, and with the public `shared-*` packs a few come for the kind of request. With it off, your rules are matched by keyword and the agent reads pack rules from the index.

### Signals: rules that bear on the code

A bullet may list signals under it: regular expressions (Go syntax) that match code holding what the rule is about.

```
- [ghost-methods] When overriding `method_missing`, pass unrecognized messages to `super`.
  signal: \bdef\s+method_missing\b
  signal: \brespond_to_missing\?
```

When an edit loads pack rules, Hunkyard matches the signals against the code being written and the start of the file: rules whose signals match come first, rules without signals next, and rules whose signals all miss last. Give a rule signals when it is about a construct you can see in code (a keyword, a call, a literal, a declaration); leave them out for rules about habits no pattern can see. A rule has at most 6 signals of at most 200 characters; a bullet with an invalid signal is skipped, and `pack seal` reports how many rules of each file have signals. Matching is linear in the code's length and stays local.

### Which pack rules come first

More pack rules can match an edit than fit. Each pack rule has a score per language: the chance, learned from graded edits, that the rule matters for that kind of file. A score starts from the rule's place in its file, so a new pack loads in its author's order, and it moves as evidence comes in:

| Evidence | Effect on the rule |
| --- | --- |
| the edit broke the rule before it was delivered | ranks higher: the agent needed it |
| the edit followed the rule before it was delivered | ranks a little lower: the agent does this unprompted |
| the edit had nothing the rule covers | ranks lower for that language |
| the edit broke a rule already in the context | ranks higher and counts as ignored, a sign its wording does not work |
| you corrected the agent on a rule, or confirmed a rule-check finding | as above |
| you dismissed a rule-check finding | ranks lower |

A rule also borrows from the other rules of its pack file: when a file's rules seldom apply to a kind of code, its untried rules start lower too. Rules with little evidence get a small bonus, so untried rules get their turn. Evidence counts half after 60 days.

Hunkyard keeps every third edit that loaded pack rules as a sample: the text written, a short piece of existing code beside it (so a rule that defers to the repository's style can be judged) and the rules that bear on it, at most 40 samples of 4,000 characters, with nothing the privacy filter rejects. Hunkyard stores the queue and scores locally. Grading sends the sampled excerpts and relevant rules to the model set in `preferences_adviser`:

```bash
hunkyard preferences pack grade --limit 10 --json
hunkyard preferences pack scores --json
```

Configured automatic maintenance also grades up to 10 queued edits per run, including runs with no new observations. Rule details in the terminal and Claude sidebar Yards show the graded evidence and the base rank by language. An individual edit can change the ordering when a pack rule’s code signals match.

### How a pack presents itself

`pack.json` may carry a `title` (at most 40 characters) and an `emoji`, which name the pack in the topic index, in `pack show` and in the Yard:

```json
{ "title": "OCD", "emoji": "📐" }
```

Write both by hand and seal again; `pack seal` keeps them. A `lines` field is accepted and ignored.

<a id="curating-rules-in-the-terminal"></a>

## The Yard

`hunkyard yard` is the terminal screen for your reviews and rules. It needs an interactive terminal on Linux or macOS.

### Today

`hunkyard yard` opens Hunkyard in the terminal on **Today**:

| Group | What it lists | `enter` |
| --- | --- | --- |
| Waiting for you | reviews waiting for your feedback, and the suggestions to decide | opens the review in the browser, or the Suggestions tab |
| Agent working | reviews whose comments the agent is handling | opens the review |
| Not answering | reviews whose server does not reply | tries to open the review |
| Paused | reviews that paused after a while without activity | resumes the review, then opens it |
| Learned in 7 days | your own rules created in the last week | shows them on the Rules tab, with the status filter on `new` |

A group with nothing in it is left out. The selected review's address is always shown, so you can open it yourself when no browser is available. The list refreshes every few seconds while Today is open, and on `r`. `4` opens **Performance** (see below); the other tabs are the Preference Yard. To review a file named `yard`, use `hunkyard ./yard`.

### Performance

`4` opens **Performance** in the terminal: the rules in use that are worth a look, by reason. A rule is listed once, under the first reason that applies.

| List | What it holds | Order |
| --- | --- | --- |
| Said again | rules you repeated to an agent in the last 7 days, since the rule was made or last changed | most often first |
| Ignored | rules that at least 2 graded edits broke although the agent had them | most edits first |
| Rarely useful | rules that cost at least 1,000 tokens in the last 7 days, with at least 3 points of graded evidence of which at most a fifth is that the rule mattered | most tokens first |
| Not sent | your own rules and packs that reached no session in the last 7 days | rules, then packs |

The selected row's detail says why it is listed and which keys answer it, then shows the rule or pack as its own tab does. Those keys work here too: `e` `E` `p` `x` and the rest on a rule, `z` on a pack rule, `d` on a pack, and space to mark several rules. Changing a rule takes it off **Said again** and **Ignored** until it happens again.

What the numbers mean:

- Sends come from the sessions used in the last 7 days, each rule counted once a session. The tokens are an estimate.
- **Said again** counts what was recorded as an observation of the rule. The detail says how many came from a session the rule was sent to; it does not tell which came first.
- Grades cover all graded edits, not only the last 7 days. A rule that no graded edit was checked against says `not graded`. An edit that followed the rule before or after it was delivered counts half. **Ignored** needs an ignored edit from the last 30 days.
- **Not sent** leaves out what the sessions cannot show or what had no chance: rules and packs added in the last 7 days, rules of a repository where no rule was sent, packs limited to some repositories, and packs with rules the agent reads on demand. With no recorded sends at all, the list is empty.

`hunkyard preferences list --json` has the same lists in `performance` (`list` is `said_again`, `ignored`, `rarely_useful` or `not_sent`, with a `rule_id` or a `pack`), and on each rule `sent_sessions`, `sent_tokens`, `said_again` and `said_again_sent`, left out when zero.

### The Preference Yard

You can curate the learned rules by hand in two places:

- `hunkyard preferences yard` opens the Preference Yard full screen in a terminal, on the same screen as `hunkyard yard`. It needs an interactive terminal on Linux or macOS; otherwise it exits 2 and points at `hunkyard preferences list --json`.
- In Claude Code, the `hunkyard-yard` mod opens the same Yard in a sidebar pane with `/yard`. See its [README](../integrations/claude-code-yard/README.md) to install it.

Both open on **Suggestions**: conflicting rules, likely duplicates, pending observations, and candidates untouched for 30 days. The **Rules** tab lists every rule, grouped by scope: global first, then each repository by name, each group under a header with its rule count, also when the scope filter shows one scope. On the Rules tab the header's right side shows the filters, as `status live · scope all · surface all`, with the search and, when they narrow the list, `N of M`; a filter you changed is bold and stays longest when the header is short of room (the title and the tab counts give way to it), and a click on one steps it as its key does. Neither UI writes the store itself. Each decision runs the matching `hunkyard preferences` command, the list reloads afterwards, and a refusal (a rule changed underneath, an imported rule, a full core budget) is shown as a sentence. Imported rules are read-only.

Every action is reachable three ways: its key, the actions menu, or the mouse. Outside Today, `enter` on a row opens the actions menu under the item's detail: one row per action the item takes now, with its key at the right, then the tab's own rows (New rule, Polish and the filters on the Rules tab, AI and model, Reload, Help, Quit). `↑` `↓` move, `enter` runs a row as its key would, and `esc` closes the menu. A conflict has one `Keep:` row per rule. A filter row steps through its values and leaves the menu open. The keys work with the menu open too.

| Where | Key | Does |
| --- | --- | --- |
| Suggestions: conflict | `c` | keep the selected rule |
| Suggestions: conflict | tab | select the next rule of the conflict |
| Suggestions: duplicate | `m` / `d` | merge them (prefilled from the suggestion) / keep them separate |
| Suggestions: pending observation | `n` / `i` | new rule from it / ignore it |
| Suggestions: stale candidate | `a` / `x` | accept / retire |
| Suggestions: any item | `A` | auto resolve it with a model (see below) |
| Suggestions | `*` | auto resolve every conflict, duplicate and pending observation |
| Rules | `a` | accept a candidate or dormant rule |
| Rules | `g` | rescope: global, or one repository |
| Rules | `e` | edit the directive |
| Rules | `E` | set the example: prefer, then avoid; on a rule with one, change or remove it first |
| Rules | `s` | choose the surfaces it loads on |
| Rules | `p` | pin, or unpin |
| Rules | `x` | retire |
| Rules | `u` | restore a rule you retired |
| Rules | `m` | merge the marked rules |
| Rules | `n` | new rule by hand: directive, scope (global or a repository, the scope filter's preselected), surfaces |
| Rules | `z` | mute a pack rule, or unmute it |
| Rules | `t` `o` `f` `b` `L` `/` | filter by status, scope, surface, pack, layer; search |
| Rules, Performance | `W` | have the model write a [check](#checks-of-your-own) for the selected rule; it shows the pattern, examples and what it would have flagged in this repository, and `y` adds it |
| Rules | `P` | polish the rules of the scope shown with a model (see below) |
| Anywhere except Today | enter | open the actions menu |
| Packs | `d` | disable the selected pack, or enable it (only a pack installed from a source) |
| Anywhere | `0` (terminal), `1` `2` `3`, `4` (terminal), `←` `→` or `h` `l` | Today, Suggestions, Rules, Packs, Performance |
| Anywhere | `j` `k` or `↑` `↓`, pageup pagedown, home end | move |
| Anywhere | space; shift+`↑` `↓` or `J` `K`, shift+pageup pagedown, shift+home end; esc | mark the selected row; mark a run of rows; clear the marks (see below) |
| Anywhere | `M` | choose the AI, model and effort auto resolve and Polish run (see below) |
| Anywhere | `D` | open `hunkyard doctor`, the setup and settings; `q` returns to the Yard |
| Anywhere | `N` `O` | start automatic maintenance, or auto polish, in the background now (needs `preferences_maintenance.host`) |
| Anywhere | `r` `?` `q` | reload, help, quit |
| In a form | enter, esc | confirm, leave the form |

A confirmation, such as the one retire asks for, is a Yes / No chooser that opens on No: `↑` `↓` and enter choose, and `y` and `n` answer at once.

#### Marking several items

Suggestions, Rules and Performance let you mark rows and act on all of them at once. space marks or unmarks the selected row, and a marked row shows `*` in the column left of its kind or status; the rule under the header counts them, as `3 marked`. Holding shift while you move marks every row you pass, the one you leave and the one you reach: shift+`↓` and shift+`↑` (or `J` and `K`, for terminals that send no shifted arrows), shift+pageup and shift+pagedown a page at a time, shift+home and shift+end to the first or last row. The run reaches from the row where you first held shift to the cursor, so moving back over it unmarks it again; a move without shift ends the run and keeps the marks. On the Rules tab the scope headers are passed over and never marked. esc clears the marks of the tab you are on. Each tab keeps its own marks, and a reload keeps the marks of items that still exist.

While a tab has marks, the keys below act on every marked item they fit instead of the selected row, and the items they do not fit (another kind, another status, an imported rule) are skipped. The footer lists them first, and the actions menu shows them with the count each fits, as `Accept 4 marked`, then **Clear marks**.

| Where | Key | Acts on the marked |
| --- | --- | --- |
| Suggestions | `a` | stale candidates: accept them |
| Suggestions | `x` | stale candidates: retire them, after one Yes / No for all of them |
| Suggestions | `i` | pending observations: ignore them |
| Suggestions | `d` | duplicates: keep them separate |
| Suggestions | `A` | every kind, stale candidates included: auto resolve them one after another, as `*` does |
| Rules | `a` | candidate and dormant rules: accept them |
| Rules | `p` | live rules: pin the unpinned ones; when every one is pinned already, unpin them |
| Rules | `x` | live rules: retire them, after one Yes / No for all of them |
| Rules | `u` | rules you retired: restore them |
| Rules | `g` | live rules: move them all to the one scope you choose; those already there are skipped |
| Rules | `m` | live rules: merge them, as before |

The items run one after another, each through the same command its single key runs, and the footer shows how far it got (`Retiring 2 of 5…`). The list reloads once, at the end. Other keys wait meanwhile; esc stops after the item running. A refusal on one item does not stop the rest. The footer then says what happened, as `Accepted 4, skipped 2.` or `Pinned 2; 1 refused:` and the first refusal. Items that were handled lose their marks; skipped and refused ones stay marked, so you can see them and try something else.

Keys that need a choice for each item work on one item at a time, and with marks they say so instead of acting: on Suggestions `c` (keep one of a conflict), `m` (merge a duplicate) and `n` (new rule from an observation); on the Rules tab `e`, `s`, `E`, `W` and `z`.

A rule may carry one example, as the [rule-writing convention](../integrations/shared/references/rule-writing.md) describes it: a `prefer` line that follows the rule and an `avoid` line that does what the rule replaces, each one line of at most 160 characters with generic names and no private names, paths or data. Give a rule one only when its pattern is easier to show than to say. Agents see it: the persona files, and the rules loaded during a session, show it under the directive as `  prefer: …` and `  avoid: …`, and it counts toward the core budget. A rule's detail shows it as `prefer` and `avoid` rows under the directive; what you originally said is listed under `said`, as evidence for the rule that is never rewritten. `E` sets the example: a prefer step, then an avoid step, each prefilled from the current example and counting its characters; on a rule that has one, it first asks whether to change or remove it. A rule you add by hand with `n` starts without one; add it with `E`. From the CLI, `edit RULE_ID --prefer T --avoid T` (both or neither) sets it and `edit RULE_ID --no-example` removes it; `merge` takes the same flags, and `create` takes `--prefer` and `--avoid`. A merge keeps the kept rule's example unless it gives one. Daily maintenance neither sets nor removes an example; auto polish can, as Polish does.

The mouse is on by default. A click does what the key it stands for does: click a tab to show it, a row to select it and the selected row again to open the actions menu, a rule of a conflict to select it, a footer hint to press its key, a menu row to run it, a chooser row to select it (click it again to choose it), a checklist row to toggle it, and Yes or No to answer. A click on a row's marker column, the two cells left of its kind or status, marks or unmarks it. Shift+click is not the Yard's: terminals keep it for selecting text. A click anywhere closes help; a click on nothing does nothing. The wheel over the list moves the selection three rows a notch. While the mouse is on, hold Shift (Option in macOS Terminal and iTerm) to select text; `hunkyard preferences yard --no-mouse` leaves the mouse to the terminal.

`A` on a suggestion asks a model to decide it. `*` does the same for every conflict, duplicate and pending observation in turn; stale candidates are left out of `*`, but `A` decides one. Each item is one model call, so cost and speed follow the chosen model and effort.

The Yard runs the CLI, model and effort set by `preferences_adviser` in `~/.hunkyard.config.json` (global config only, so a repository cannot choose which model runs or at what cost). Automatic maintenance keeps its own `preferences_maintenance` setting.

```json
{"preferences_adviser": {"host": "claude", "model": "claude-sonnet-5-5", "effort": "medium", "polish": {"model": "claude-opus-5-5", "effort": "high"}}}
```

Every part is optional. Without `host` the Yard uses the first of `claude` and `codex` installed; a host that is set but not installed is an error rather than a switch to the other CLI. A model or effort left out takes its job's default for that host:

| Job | Claude | Codex |
| --- | --- | --- |
| Auto resolve: one small decision per item, while you watch | `claude-sonnet-5-5`, `medium` | `gpt-6.2-sol`, `medium` |
| Polish: reviews a whole scope's rules | `claude-opus-5-5`, `high` | `gpt-6.2-sol`, `high` |

`M` (or **AI and model** in the actions menu) chooses from inside the Yard. The first step, **Use for**, says which jobs the choice is for: **Auto resolve and Polish** (selected first), **Auto resolve only** or **Polish only**. Then come the AI (one not installed is dimmed and cannot be chosen), the model (the known models, **Other…** for any model id of letters, digits, `.`, `-`, `_` and `:`) and the effort (`low`, `medium` or `high`). Each step opens on what the chosen job runs now; for both jobs, on what auto resolve runs. A model or effort that is the job's default is marked `default`; for both jobs, where the two defaults differ, each is marked `default for auto resolve` or `default for polish`. Both jobs share one AI, so **Polish only** skips the AI step and its title names the AI Polish runs on.

Enter on the effort writes `preferences_adviser` to `~/.hunkyard.config.json`, keeping every other key, and the Yard switches at once. For both jobs it sets `host`, `model` and `effort` and the same model and effort under `polish`; for auto resolve only it sets `host`, `model` and `effort` and leaves `polish` (except a polish model of the old AI when the AI changes); for Polish only it sets `polish` alone. The footer names what changed: `Auto resolve and Polish now use claude · claude-fable-5-2 · medium.`, `Auto resolve now uses …`, or `Polish now uses …`; when a choice for auto resolve alone moves to another AI, it adds what Polish now uses there. `esc` at any step leaves the setting as it was. `M` is refused while an auto resolve runs. Help (`?`) shows both choices on its last lines, `auto resolve: …` and `polish: …`, and then when automatic maintenance and auto polish run next, `maintenance: next in 9h` and `auto polish: next in 5h` (or `running`, `idle`, `off`), read again at every reload, followed by the auto polish tip while it is off and there is something to polish.

While the model works, the right pane shows the item and the model's notes as they arrive. What happens next depends on the decision:

- Keep separate, ignore and accept apply by themselves. With `*` they are listed at the top of the pane and the run moves on.
- Merge, keep one, retire and new rule are shown as a proposal: `y` applies it, `e` opens it in the merge or new-rule form to change the wording first (merge and new rule only), and `n` discards it. With `*` the run waits at each proposal.
- A merge or a new rule may come with an example when the model finds the pattern easier to show than to say. The proposal shows it as `prefer` and `avoid` rows, and `e` asks for both after the wording. An example the Yard cannot use (two lines, too long, private details) is dropped and the proposal says `example dropped:` and why; the rest of the proposal stands.
- The model may leave an item as it is; the pane says why.

`esc` stops a run and ends the CLI process; nothing half-applied remains. When a `*` run ends, the footer counts what was applied, discarded and left as is. An error (no CLI, not logged in, no usable decision) shows in the pane as one sentence and stops the run. When the CLI is not logged in or its login has expired, `l` runs its login command in the same terminal: the Yard steps aside, the login prints its link, and the Yard returns when it finishes.

The prompt sends the item's rule texts, their examples, what you said and the observation excerpt to that CLI's model provider, as automatic maintenance does.

`P` on the Rules tab polishes the rules: the same AI, with the Polish model and effort of the table above, reviews a whole scope's rules and proposes merging the ones that say the same thing, rewording the ones that break the rule-writing convention, and adding, replacing or removing a rule's example. The pane's title names the model it runs. It covers your own live rules of the scope the scope filter shows, whatever the other filters hide; imported and retired rules are left out. With the filter on all scopes it first says how many rules, scopes and model calls that is and asks, opening on No; `o` shows one scope to polish only that.

The method is the `hunkyard` skill's `polish.md`, so an agent you ask to polish your preferences works the same way and recommends the commands for you to run. Every wording it proposes follows one convention, [How a preference rule is written](../integrations/shared/references/rule-writing.md), and auto resolve follows it too when it writes a merged or new directive: one imperative sentence for one behaviour, the condition first, the replacement named rather than a bare prohibition, specific enough to check in a diff, no emphasis words, nothing incidental. It also says when a rule gets a prefer and avoid example, and both proposers follow that too.

Rules go to the model a scope at a time, at most 80 to a call, a larger scope in even parts. The pane shows which scopes the call covers and the model's notes as they arrive, and counts the calls when there are several. Then the Yard walks the proposals one at a time, each with its place (`2 of 7`): the rules it touches, the new wording, the example as `prefer` and `avoid` rows when it gives or removes one, the scope when a merge changes it, and why. An example comes with a merge or a rewording, or by itself (`PROPOSAL  example`) for a rule whose wording is fine; an invalid one is dropped from its merge or rewording with an `example dropped:` note. `y` applies it with the same merge or edit a key would run, `e` opens the merge form, the directive editor or the example form on what it proposes first (the example steps follow the wording), `n` discards it, and `esc` stops the walk. Nothing is applied without `y`. A proposal for a rule that has gone since, or one that names rules or wording the Yard cannot use, is dropped. The footer ends with the tally, such as `Polish: 3 applied, 2 discarded, 1 dropped.` When the CLI is not logged in, `l` logs it in here, as for auto resolve, and `P` starts the polish again.

A polish sends the directives of the scope's rules, and for each rule its example and what you said when it was learned, to that CLI's model provider.

The two UIs differ in these ways:

- The terminal also has the Today and Performance tabs. The sidebar has Suggestions, Rules and Packs.
- The terminal quits with `q` or ctrl+c. The sidebar has no quit key; `/yard close` closes it.
- The terminal leaves a form, the actions menu or help, clears the marks and stops a batch with esc. The sidebar uses ctrl+g or the button under them (`cancel`, `close`, `clear marks`, `stop`), because Escape never reaches a Claude Code pane.
- The terminal's `A` runs the claude or codex CLI and can apply its decision, and the terminal has `*`. The sidebar's `A` asks this session's Claude about the selected item instead, or with marks about every marked item in one prompt. Claude answers in the conversation and changes nothing; you apply its answer with the pane's keys.
- The terminal's `P` runs that CLI and applies the proposals you confirm. The sidebar's `P` asks this session's Claude to polish the scope shown with the `hunkyard` skill. Claude lists what it proposes and changes nothing.
- The terminal sets a filter you changed in bold. The sidebar draws each line in one tone, so its header shows the same filters without setting one apart.

Both take the pointer and the wheel the same way.

In both, pasted text only ever lands in a text field, never runs as keys.

What each decision does:

| Decision | Command | Effect |
| --- | --- | --- |
| Accept | `accept RULE_ID` | The candidate or dormant rule becomes at least active. |
| Pin | `pin RULE_ID` | The rule becomes core and loads at every session start. |
| Unpin | `unpin RULE_ID` | Removes the pin; status follows the evidence again. |
| Retire | `retire RULE_ID` | Stops applying the rule; its evidence is kept. |
| Restore | `restore RULE_ID` | Undoes your retire; status is recomputed. |
| Rescope | `rescope RULE_ID --scope global\|repository [--repo-key K \| --cwd DIR]` | Moves the rule in place and keeps its ID. Refused when a live rule with the same directive exists at the target scope. |
| Edit | `edit RULE_ID [--directive T] [--surface S]... [--prefer T --avoid T \| --no-example]` | Rewrites the directive (at most 240 characters), the surfaces or the example in place. |
| Merge | `merge --into RULE_ID --from RULE_ID... [--directive T] [--scope S] [--surface S]... [--prefer T --avoid T \| --no-example]` | The kept rule takes the observations of all of them and keeps its example unless the merge gives one; the others are superseded and their guards move to it. |
| Resolve | `resolve RULE_ID` | Keeps this rule and retires the personal rules it conflicted with; an imported one is superseded by it instead. |
| Separate | `separate RULE_ID RULE_ID...` | Records that the rules are not duplicates, so the suggestion goes away. |
| Ignore | `ignore OBSERVATION_ID` | Marks a pending observation processed with no rule. |
| Create | `create --from OBSERVATION_ID --directive T --scope S --surface S... [--prefer T --avoid T]` | Creates an explicit rule with that observation as its evidence. |
| New rule | `create --directive T --scope S [--repo-key K \| --cwd DIR] --surface S...` | Adds a rule by hand, as `n` on the Rules tab does: an explicit rule whose evidence is its own directive, without an example. A repository scope without `--repo-key` or `--cwd` is the current directory's repository. A directive with private details is refused. |

No decision counts as evidence: observation and session counts stay as they were, except that a rule added by hand counts its directive once as an explicit observation. An agent may run `list`, `accept`, `pin`, `restore`, `separate`, `ignore` and `create`. The preference hook refuses `merge`, `resolve`, `edit`, `rescope`, `unpin` and `retire` from an agent, because they can stop a rule applying; run those yourself, in a Yard or with `! hunkyard preferences …` in the CLI.

Keep three things in mind:

- Pins and separations bind daily maintenance. It will not merge away, supersede, quarantine or rescope a pinned rule, or merge rules you kept separate. Accept, rescope and edit do not bind it.
- A pin is refused when the scope's `core.md` would then exceed its 600-token budget and drop a core rule, and so is an example for a core rule that would. Examples count toward the budget. The refusal says how full the budget is.
- Upgrading is one-way for the store. Once it holds an accepted or pinned rule, or a rule with an example, an older `hunkyard` binary cannot read it.

## Telemetry

Telemetry is off by default. When you turn it on, every Hunkyard process on your machine appends one line per event to a local file. Nothing is uploaded: the files stay on your disk until you send an export to someone yourself. It exists so a maintainer can see how an agent really uses Hunkyard, and you can read every file it writes.

**What is recorded.** Counts, durations, versions and fixed names:

- Commands: the subcommand (`preferences list`) and the names of the flags used, from Hunkyard's own list of flags (anything else on the command line is dropped), when it started and, for short commands, how long it took and its exit code. Flag values are never recorded.
- Preference hooks such as SessionStart, SubagentStart, UserPromptSubmit, PreToolUse, and Stop record their duration and outcome. Post-tool events count edit and verification-tool results. With model-request telemetry enabled, Codex also records attempt outcomes and provider-reported token counters when available.
- Rule delivery: how many rules and estimated tokens each delivery sent, by layer and by pack, how many of them were sent again after a compaction the host did not announce, and how many eligible rules were left out. Pack topic hints and explicit pack reads have separate counts. Reads include whole-pack or topic scope and a hashed session when the host provides one.
- Captures, guard checks, maintenance and polish runs, pack actions (`install`, `kit_install`, `update` and `remove`), update checks, and review rounds and feedback waits (round number, file and comment counts, durations).
- What chose the rules sent with a prompt when rule learning is on: whether the prompt was scored, came before enough prompts were judged, or could not be scored, and how many rules of your own and from packs there were. After each judging run, how many of the rules found relevant were in the agent's context, counted apart for your own rules and pack rules.
- Errors, as a short fixed class such as `store_locked`, never the error text.
- The Hunkyard version, how it was installed and the host (`claude` or `codex`). An export's `summary.json` adds the operating system and architecture.

**What is never recorded.** Prompt text, code, diffs, file contents, comment bodies, rule directives, file paths, branch names, repository names or URLs. Identifiers are hashed. A repository is its 12-character hash only, a session is the first 12 hex digits of the SHA-256 of the host's session ID, and a pack keeps its name only when it comes from `github.com/BSH2409/hunkyard-packs`; any other pack appears as `private-` plus a hash of its name. Topic names follow the same policy. A test (`TestTelemetryNeverRecordsContent`) runs hooks, comments, pack installs and an export against marker text and fails if any of it reaches the files.

**Where it lives.** `~/.hunkyard/telemetry/`, one file per day named `events-YYYY-MM-DD.jsonl`. Files are readable by you only. Files seven days old are compressed to `.jsonl.gz`, and compressed files older than 56 days are deleted. Hunkyard does this with the first event of each day. Hooks must stay fast, so only the SessionStart hook does it, at most once a day (it keeps a `.last-sweep` file in the folder); the per-prompt and tool hooks never do. Set `HUNKYARD_TELEMETRY_DIR` to keep the folder somewhere else.

**Turning it on and off.**

```bash
hunkyard telemetry on        # writes "telemetry": true to ~/.hunkyard.config.json
hunkyard telemetry off
hunkyard telemetry status    # recording status and stored files (--json for scripts)
hunkyard telemetry summary --days 7  # aggregate local events, delivery, and pack reads as JSON
```

The setting is global config only. `HUNKYARD_TELEMETRY=1` or `0` overrides the config. A running review daemon notices `off` within a few seconds.

To collect Codex model-attempt counts, enable telemetry and set `"telemetry_model_requests": true` in `~/.hunkyard.config.json`. Rerun `hunkyard preferences install-hook --host codex --json` and review the new handler in Codex. A Codex version with `PostModelRequest` support is required. Changing the setting back to `false` stops model-attempt recording, and reinstalling removes the handler.

**Reading usage.** The summary counts pack suggestions, rule deliveries, whole-pack and topic reads, and reads with session attribution. Older reads appear under unknown scope. `prompt_choices` and `rule_coverage` total what chose the rules for a prompt and how many needed rules the agent had; a rule the agent read with `pack show` counts as missing. The summary also totals tool outcomes by category and model-attempt outcomes and token counts when those events are available. The `pack_hint_decisions` totals cover evaluated prompts, including those with no match. `pack_hint_blocks` counts rejected candidates by reason. A single decision may have multiple blocked candidates. A suggestion records that Hunkyard offered a topic. A read records that the topic or pack was opened. Rule adherence requires separate evidence.

**Sharing it.** `hunkyard telemetry export [--out FILE] [--days N]` writes a `.tar.gz` of the event files (the last `N` days with `--days`) plus the same aggregates in `summary.json`, and prints its path. Look inside before you send it.

**Deleting it.** Run `hunkyard telemetry off`, then delete the `~/.hunkyard/telemetry/` folder. Nothing else depends on it.

## Local-only behavior

Hunkyard sends no telemetry or analytics. It shares nothing remotely unless you set up [Notify](#hunkyard-tools), and contacts GitHub about pull requests only for [Review requests](#review-requests), through your own `gh`. The opt-in [Telemetry](#telemetry) mode only writes local files. On a release install, interactive commands and the status line of [Hunkyard tools](#hunkyard-tools) look up the latest release tag on github.com at most once a day; the status line also fetches the sources of your installed packs with `git` (turn both off with `no_update_check` or `HUNKYARD_NO_UPDATE_CHECK=1`), and `hunkyard update` downloads the release you ask for from GitHub Releases; both use their own HTTPS client limited to `github.com` and GitHub's release download hosts, and send nothing about you or your repositories. Installing or updating a pack or kit from a Git URL runs `git clone` on that address. `hunkyard notify` posts to the chat webhook you set, and nowhere else. Hunkyard makes no provider requests itself. It runs your installed `claude` or `codex` CLI, which contacts its own provider, when you use auto resolve, Polish or `W` in the Yard, message an agent you invited to a review's chat, run `pack grade`, or turn on automatic maintenance or [rule learning](#rule-learning). [The privacy policy](../PRIVACY.md) lists what each one sends. Browser libraries and fonts ship inside the binary. Git is the only supported version control system. The process HTTP transport rejects external destinations before DNS/proxy use, and the review page's CSP restricts it to local assets. A page under review (live mode or HTML preview) loads its own fonts, scripts and images as it does when opened directly; set `HUNKYARD_BLOCK_EXTERNAL=1` to keep it to local resources. Git runs without remote lazy fetching, external diff/textconv/filter helpers, or filesystem monitor hooks. A working-tree review is refused when any file in it has a Git clean/process filter (including LFS), changed or not. Name the files or folders without one (`hunkyard src`), or use a committed `--range` comparison. Binary changes stay in the file list as metadata, with raw bytes preserved in private review snapshots; a file is binary when its extension says so or, as in Git, when its first 8,000 bytes contain a NUL byte. Changed PNG, JPEG, GIF and WebP files show the before and after images side by side, with **Slider** and **Onion skin** comparisons; the images are served only to the review page (10 MB per image). SVG is reviewed as source. Live mode and HTML preview run pages only from this machine (loopback origins and local files); remote review commands are disabled.

The launching Codex/Claude session still communicates with its model provider as usual. Its tools and permissions remain under the host's control. Hunkyard itself only exchanges local HTTP and private files. This is an application-level boundary, not an operating-system network sandbox.

Review state lives under `~/.hunkyard`; credentials use private owner files and HTTP headers, never browser storage, URLs, or command arguments. Preference generations and compatibility mirrors use the existing canonical store. Do not hand-edit generated files.

## Development

From this checkout, with Go 1.26 or newer:

```sh
mkdir -p "$HOME/.local/bin"
go build -o "$HOME/.local/bin/hunkyard" ./cmd/hunkyard
```

Ensure `~/.local/bin` is on `PATH`. Run the tests with:

```sh
go test ./...
go test -race ./internal/preferences ./internal/feedback ./internal/session ./cmd/hunkyard
npm ci --ignore-scripts --no-audit --no-fund
npm run test:frontend
npm run verify-assets
```

Node/npm are development tools; running the built binary does not need Node. Vendored assets are already checked in. Browser acceptance tests live under `test/e2e` and use temporary repositories and homes.

MIT licensed; see [LICENSE](../LICENSE).
