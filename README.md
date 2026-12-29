<div align="center">

<img src="docs/images/logo.png" alt="Hunkyard robot logo" width="160">

# Hunkyard

**Your agent writes code. You review it, and your corrections stick.**

A local tool for engineers who work with Claude Code and Codex. Review the agent's work in the browser, turn your corrections into rules that later sessions receive, and block the commits that break them.

[Quick start](#quick-start) · [Reviews](#reviews) · [Rules](#rules) · [Setup and terminal](#setup-and-terminal) · [Full guide](docs/guide.md)

</div>

![Hunkyard showing a split diff with a blocking inline comment on a login cooldown boundary](docs/images/code-review.png)

*A review of a login limiter: the code handles “after 15 minutes,” but the reviewer asks for “exactly 15 minutes” too. Example data shown throughout.*

## What it does

| Part | What you get |
| --- | --- |
| [Reviews](#reviews) | Diffs, plans, running apps and HTML pages in the browser, with inline comments that go back to the agent session that opened the review |
| [Rules](#rules) | Corrections and conventions saved as rules, and delivered to later Claude Code and Codex sessions when they apply |
| [Guards and checks](#guards-and-checks) | Commits and pushes blocked when they break a rule, and added lines checked at the end of a turn and in reviews |
| [Rule packs](#rule-packs) | Conventions shared with a team through a folder or Git repository |
| [Setup and terminal](#setup-and-terminal) | `hunkyard doctor` to set up and repair, `hunkyard yard` for reviews and rules in the terminal |

```mermaid
flowchart LR
    A["Agent session<br/>writes code"] --> B["You review<br/>in the browser"]
    B -->|"Feedback"| A
    B -->|"Corrections"| C["Rules"]
    P["Rule packs"] --> C
    C -->|"Delivered by hooks"| A
    C -->|"Guards and checks"| A
```

Hunkyard is one Go binary with its browser assets embedded. It uses your existing CLI session's tools, permissions and model connection.

## Quick start

### 1. Install Hunkyard

On **Linux or macOS** (Intel or ARM64):

```sh
curl -fsSL https://raw.githubusercontent.com/BSH2409/hunkyard/main/install.sh | bash
```

The installer checks prerequisites, downloads the latest release, verifies its SHA-256 checksum, and installs it to `~/.local/bin` without sudo. It adds that directory to your Bash, Zsh or Fish startup file if needed and sets up Tab completion; open a new terminal or run the printed PATH command to use it immediately. Update later with `hunkyard update`.

You need **Bash, Git, curl**, and either **sha256sum** or **shasum**. Go and Node are not required. On native Windows, download a binary from [Releases](https://github.com/BSH2409/hunkyard/releases/latest), or run the installer in WSL.

<details>
<summary>Build from source instead</summary>

With Git and Go 1.26+ installed:

```sh
git clone https://github.com/BSH2409/hunkyard.git
cd hunkyard
mkdir -p "$HOME/.local/bin"
go build -o "$HOME/.local/bin/hunkyard" ./cmd/hunkyard
```

Add `~/.local/bin` to your `PATH`. Node is only needed for frontend development.

</details>

Run `hunkyard` in a repository with changes. It opens the review in your browser at `http://localhost:5000` by default. [Install a specific version or choose another directory →](docs/guide.md#install-a-release)

### 2. Connect your coding agent

`hunkyard doctor` sets up everything below from one menu. To do it by hand, install the skill, which runs reviews and saves rules:

```sh
hunkyard install --global claude   # Claude Code
hunkyard install --global codex    # Codex
```

Then install the hooks, which deliver your rules to every session and run your guards and checks:

```sh
hunkyard preferences install-hook --host claude
hunkyard preferences install-hook --host codex
```

Start a new CLI session, then use **`/hunkyard` in Claude Code** or **`$hunkyard` in Codex** to open a review. Existing integration files are kept unless you pass `--force`.

### 3. Open a review

Run these from the repository you want to review:

```sh
hunkyard                              # working changes
hunkyard --range HEAD~3..HEAD          # exact commit range
hunkyard --range main...HEAD           # compare from the merge base
hunkyard src/auth.go src/auth_test.go  # selected code changes
hunkyard README.md                    # a Markdown document
hunkyard live http://localhost:3000    # a running local app
hunkyard preview docs/page.html       # a local HTML page
```

Use `--port 0` for a free port or `--no-open` to print the URL without opening a browser. A review you open from the terminal yourself does not reach an agent; for that, ask your agent to open it.

> **Running in Docker?** Publish `-p 127.0.0.1:5000:5000` and open the URL on the host. The server binds to `0.0.0.0` by default and its browser API has no network authentication. Outside Docker, `--host 127.0.0.1` restricts listening to this machine. [Docker setup →](integrations/docker/README.md)

## Reviews

1. **Open a review.** Use `$hunkyard` in Codex or `/hunkyard` in Claude. Choose working changes, a commit range, or specific files.
2. **Leave feedback where it belongs.** Comment on a line or range, reply in a thread, and mark issues as blocking. Review plans as rendered Markdown or pin comments to a running app.
3. **Publish your decision.** Choose Comment, Request changes, or Approve. You can add a summary and select skills offered by the launching agent. Unresolved blocking comments and unanswered blocking decisions keep approval disabled.
4. **Review the next round.** The same agent session applies the feedback and replies. Use **Since last review** to focus on its latest edits. Repeat until you're ready to approve.

<details>
<summary>See the submit dialog</summary>

![Submit review dialog with a review summary, Request changes selected, and approval blocked by an unresolved comment](docs/images/submit-review.png)

Comments are saved as you write. The agent receives them when you submit.

</details>

### What you can review

| Review | What you see | Try it |
| --- | --- | --- |
| Code changes | Split or unified diffs, inline threads, viewed files, and changes since your last review | `hunkyard` |
| Commit ranges | A fixed comparison or a comparison from the merge base | `hunkyard --range main...HEAD` |
| Plans and Markdown | Rendered documents with comments tied to source lines | `hunkyard plan.md` |
| Local apps and HTML | The page itself, with comments pinned to elements and screenshots for the agent | `hunkyard live http://localhost:3000` |
| Changed images | Before/after, slider, and onion-skin views for PNG, JPEG, GIF, and WebP | Include image changes in a Git review |

### Review the document, too

Read a plan as a document, comment on a table row, and keep the feedback attached to its source lines. Markdown in a Git review can switch between Document and Diff views.

![Rendered Markdown review with source-line gutters, a behavior table, and a comment asking for a cooldown boundary test](docs/images/document-review.png)

### Bring more context into the diff

- Import coverage, test results, and static-analysis findings with `hunkyard annotate`. Findings appear beside the code; uncovered changed lines get a red edge.
- Check the impact pill for tracked files that mention changed symbols, grouped into callers and tests. These are text matches, not a call graph.
- Order files **By risk** using sensitive paths, change size, test coverage, and open rule findings.
- Let the agent ask you a question with `hunkyard ask`. Your answers return with the next published review.
- In a live review, follow the agent's checklist of screens and mark each one reviewed.

[Review tools and annotation commands →](docs/guide.md#review-tools)

## Rules

“Fix this boundary case” belongs to this change. “Always test exact time boundaries” is a rule for the next one.

Hunkyard finds reusable corrections in your review comments and in the prompts you type to the agent. Clear ones become rules, uncertain ones wait for you to decide, and feedback about one task is left out. Agent replies and imported tool findings never count as evidence. With the hooks installed, each session gets your core rules at the start and the others when a prompt or an edited file needs them.

A rule applies everywhere or to one repository, and a repository's rules win over your global ones.

### Guards and checks

- **Guards** look at an agent's `git commit` and `git push`, and block one that breaks a rule: a file that must not be committed, a commit message in the wrong format, a commit you did not ask for. Only you can let it through.
- **Checks** look at the lines the agent added, at the end of a turn and in reviews. Use a built-in one, or define your own with a pattern or a script.

Guards catch an agent's ordinary commands; they are not a sandbox. [Guards and checks →](docs/guide.md#guards)

### Rule packs

A pack is a folder of Markdown rules. Install one from a folder or Git repository, for every repository or only some, or commit one to a repository for everyone who works in it. You can turn off a single rule of a pack, and your own rules win over the packs you install. [Team packs →](docs/guide.md#team-packs)

Rules, guards and packs work on macOS and Linux, including WSL. On native Windows only reviews are supported.

[How rules are learned and delivered →](docs/guide.md#go-backed-coding-preferences)

## Setup and terminal

| Command | What it opens |
| --- | --- |
| `hunkyard doctor` | Checks of the skill, hooks, rule store and settings, with fixes |
| `hunkyard tools` | Tools for Claude Code and Codex: undo, guards, usage, handoff, tests after edits, messages to your chat and more |
| `hunkyard yard` | Reviews waiting for you, suggestions to decide, your rules and packs, and rules that are ignored or rarely help |
| `hunkyard stats` | Rounds per review, time to approve, and the rules behind your comments |

In Claude Code, the [`hunkyard-yard` mod](integrations/claude-code-yard/README.md) opens suggestions, rules and packs in a sidebar with `/yard`.

## What stays local

Reviews work with local files and Git objects. Hunkyard requires no GitHub account, push, or remote fetch. Reviews and rules stay under `~/.hunkyard`; browser libraries and fonts ship in the binary. Hunkyard sends no telemetry (an opt-in local usage log is off by default; see the guide); a release install looks for a newer release once a day and installs it (`auto_update` turns that off), and the Claude Code plugin also fetches your rule packs' sources; `no_update_check` turns all of it off.

Your coding agent still uses its model provider as usual. Some features also run your installed `claude` or `codex` CLI: automatic rule maintenance once you turn it on, the Yard's auto resolve, Polish and check writing, and messages to an agent you invite to a review's chat. Pages opened in live or preview mode can load their own external resources; `HUNKYARD_BLOCK_EXTERNAL=1` restricts them to local resources.

[Local-only behavior and storage details →](docs/guide.md#local-only-behavior) · [Privacy policy](PRIVACY.md)

## Keep going

| Read about | Where |
| --- | --- |
| Review rounds, idle pause, inbox, and insights | [Reviews](docs/guide.md#reviews) |
| Rules, guards, packs and the Yard | [Coding preferences](docs/guide.md#go-backed-coding-preferences) |
| Settings and where each can be set | [Configuration](docs/guide.md#configuration) |
| Codex and Claude setup | [Integrations](integrations/README.md) |
| Live app review and HTML preview | [Live mode](docs/live-mode.md) |
| Scripts that run when you submit a review | [Command hooks](docs/agent-hooks.md) |
| How the host receives and processes feedback | [Local review protocol](integrations/shared/references/review-workflow.md) |
| Building, testing, and contributing | [Development](docs/guide.md#development) · [Contributing](CONTRIBUTING.md) |

[MIT license](LICENSE)
