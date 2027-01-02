# Hunkyard — Development Guide

Single-binary Go CLI for engineers who work with coding agents (Claude Code, Codex). It has a browser review UI for diffs, plans, live apps and HTML; preferences that turn corrections into rules and deliver them to later sessions through hooks; team rule packs; guards and checks that block a command or mark a line in a review; a terminal Yard and setup menu (`hunkyard yard`, `hunkyard doctor`); and local usage insights.

## Project map

```
hunkyard/
├── cmd/hunkyard/            # package main — thin CLI (main.go, cli_*.go, wire.go)
├── internal/            # Core logic packages (daemon, server, session, github, vcs, preferences, yardtui = terminal Yard, doctortui = `hunkyard doctor`'s screen, termui = the terminal layer the full-screen menus share, toolstui = `hunkyard tools`'s screen, statusline = draws Claude Code's status line from the `statusline.*` options, for the real line and the screen's preview alike, usershell = runs a command the user wrote, with everything it starts, handoff = `hunkyard handoff`: reads Claude Code and Codex session files, undo = snapshots around agents' shell commands, reviewrequests = reviews that people request on GitHub, telemetry = opt-in local usage log, …)
├── web/                 # Embedded frontend assets (Go package webassets; embed.go)
│   ├── index.html       # HTML shell — code-review OR live-mode script fork
│   ├── app.js           # Code-review mode JS
│   ├── live-mode*.js    # Live-mode modules
│   ├── hunkyard-agent.js / agent-*.js / agent-marker.css  # Injected iframe scripts
│   ├── hunkyard-*.js        # Shared renderer, SSE, draft, comment UI modules
│   ├── style.css / style-live.css / theme.css
│   ├── __tests__/       # Node.js unit tests (node --test)
│   ├── pierre/          # Vendored @pierre/diffs + Shiki (split ESM, gzip; scripts/build-pierre.mjs)
│   ├── inter/           # Vendored Inter interface font (variable Latin woff2 subsets and licence)
│   ├── katex/           # Vendored KaTeX (JS, CSS, woff2 fonts) for Markdown math, loaded on first use
│   └── *.min.js         # Vendored markdown-it, DOMPurify, mermaid, diff-match-patch, gemoji (emoji shortcodes)
├── integrations/        # Drop-in config files for AI coding tools (claude-code, codex), plus the claude-code-tui and claude-code-yard mods and claude-code-tools, the `hunkyard-tools` plugin (`hunkyard tools`; codex-tools is the one for Codex), which takes the Yard in through `integrations/embed.go`
├── docs/                # User guide and reference docs
├── scripts/             # Asset builds, budgets, bench comparison, roundtrip runner
├── test/                # Test harnesses, E2E, roundtrip docs, shared fixtures
├── Makefile
├── package.json
└── copy-deps.js         # Copies npm deps into web/ for embedding
```

## Key architecture decisions

1. **All frontend assets embedded** via Go's `embed.FS` — produces a true single binary
2. **No frontend build step** — vanilla JS, no npm/webpack/framework. npm is only for fetching vendor libs.
3. **Two modes**: "git" mode (auto-detect changes, optionally restricted to selected code paths) and "files" mode (explicit Markdown documents, unchanged files, or files outside Git)
4. **markdown-it for parsing** — chosen because it provides `token.map` (source line mappings per block)
5. **Block-level splitting** — lists, code blocks, tables, blockquotes split into per-item/per-line/per-row blocks so each source line is independently commentable
6. **Diff rendering is `@pierre/diffs`** — the review list (git and files mode) is one Pierre `CodeView`: virtualization, sticky headers, Shiki highlighting in a worker pool, word diffs, split/unified, context expansion. Hunkyard supplies the file header, comments/forms as annotations, keyboard focus and jumps. Rendered markdown (Document view) is Hunkyard's line-block document inside a Pierre item. See `docs/frontend-js.md`.
7. **Comments reference source line numbers** — stored in `~/.hunkyard/reviews/<key>/review.json` with per-file sections
8. **Real-time output** — review file written on every comment change (200ms debounce)
9. **File watching** — git mode polls `git status --porcelain`; files mode polls mtimes; reloads via SSE
10. **Docker-ready listener** — server binds to `0.0.0.0:5000` by default; browser URLs use localhost and CLI requests use loopback. Use `--host 127.0.0.1`, `HUNKYARD_HOST`, or global `host` for local-only listening. Network binding is enabled by default and can be disabled with `HUNKYARD_ALLOW_UNAUTHENTICATED_NETWORK=0`. The browser API has no network auth; publish Docker ports on host loopback. Live and preview reviews also listen on the review port plus one (the proxy or preview server, each on its own origin), so publish that port too. Without an explicit port, a review whose default port is busy starts on a free one; `~/.hunkyard/available-ports` (one port per line, `#` comments) limits the choice to ports the browser can reach (`cmd/hunkyard/available_ports.go`).
11. **Two-level config** — `~/.hunkyard.config.json` (global) merged with `.hunkyard.config.json` (project), CLI flags override both. Keys such as `agent_cmd` and `plan_approve_mode` are global-only (prevents malicious repos from hijacking agent commands or weakening Claude Code permissions)
12. **Headless CLI comment** — `hunkyard comment` writes directly to the review file without starting the server; SSE notifies any running server
13. **Comment threading** — comments support nested replies and a `resolved` boolean. Review file schema nests replies inside each comment's `replies` array.
14. **Centralized review storage** — `~/.hunkyard/reviews/<key>/` (`review.json`, snapshots, attachments, feedback) keyed by cwd + branch (git mode) or cwd + args (file mode)
15. **VCS abstraction** — `vcs.go` defines a backend interface; `git_vcs.go` is the only implementation. `--vcs` and the `vcs` config key accept only `git`.
16. **Pluggable renderers** — `web/hunkyard-renderers.js` registry; two registration kinds: `kind: 'fence'` (by info string, `langs`) and `kind: 'file'` (by glob, `paths`, `Source / <label>` toggle (`Diff / <label>` in git mode), `viewMode: 'rendered'`). Built-in mermaid (`hunkyard-renderer-mermaid.js`) covers ```` ```mermaid ````, `*.mermaid`, `*.mmd`, and injects `mermaid.min.js` only on the first diagram (not in `index.html`). New renderers ship in `web/` (no external script loading). See `docs/renderers.md`.
17. **Focus mode** — sub-views over the file list: file focus, range focus (`--range A..B`), stacked focus (range layer in a stacked PR). Lives in `internal/focus/focus.go`, `internal/session/session_focus.go` and `/api/focus`.
18. **Self-update and store format** — `internal/buildinfo` holds the ldflags-stamped `Version`/`Commit`/`Date`/`Distribution` and `InstallSource()`. `internal/selfupdate` runs `hunkyard update` (download beside the binary, SHA-256 against `checksums.txt`, `--version` check, swap keeping `hunkyard.old` — a hard link plus one rename on Unix, kept until the next update; rename-aside on Windows, removed on the next run; a kept binary still in use is renamed `.hunkyard-retired-*` and removed later — then the new binary's `_post-update`; rollback on failure) and the daily notice cache `~/.hunkyard/update-check.json`. The preference store is `<root>/preferences` (root `~/.hunkyard`, or `$HUNKYARD_PREFERENCES_HOME`) and carries `store.json` (`{"format","written_by"}`; absent = format 1). `preferences.CurrentStoreFormat` is the format this binary writes; a newer store is refused (`StoreTooNewError`), an older one is upgraded with a backup by `_post-update`, user-run `preferences` commands, the Yard and `_serve` — never by hooks — and `commitLocked` refuses to write into an older store. Until format 4 the store was `~/.agents/hunkyard-preferences`: `store_location.go` finds it there for reading, renames it into place during the upgrade and back when the upgrade fails; `store_references.go` then updates what points at it (Claude Code settings, crontab) but leaves Codex hooks alone, since Codex trusts a hook by its text, so `resolveConfig` reads `~/.agents` as the default root. Locks for host settings and the config file live under `~/.hunkyard`, never beside the file they guard. Add a store change as a new `storeUpgradeSteps` entry and bump `CurrentStoreFormat`. `_post-update` also refreshes the installed integrations in every Claude Code profile (`~/.claude`, `~/.claude-*`, `$CLAUDE_CONFIG_DIR`) and for Codex, and deletes the skill files listed in `cmd/hunkyard/retired_skills.go` when their hash matches a published version; edited files stay, with a warning.
19. **One agent skill** — `integrations/*/skills/hunkyard/SKILL.md` covers reviews and preferences and stays short. Its reference files are generated: edit `integrations/shared/references/` and run `go run cmd/hunkyard/gen_skill_references.go`. The step-by-step flow lives in command output instead: `feedback.WithNextStep` adds `next_command` and `instruction` to feedback results. The preference hooks add a standing note and the state of open reviews at session start and after a compaction (`sessionStartLimit` keeps the text below the length Claude Code replaces with a preview), and a reminder when a prompt reads like a correction (`internal/preferences/correction_cue.go`).

<important if="you are writing a plan, design doc, or implementation proposal, or about to commit">
Do not commit plan files to the repo — keep them as untracked local files (or in `/tmp`). This includes `*-plan.md`, `*-proposal.md`, and other AI-generated design docs. Repo history should contain implementation, not planning artifacts. Exception: test fixtures under `test/` that a test explicitly reads.
</important>

<important if="you need to build, test, lint, or run hunkyard">

```bash
go build -o hunkyard ./cmd/hunkyard                           # Build
go test ./...                                         # Run all tests
gofmt -l .                                            # Check formatting (should be clean)
golangci-lint run ./...                               # Lint (should be clean)
make build-all                                        # Cross-compile to dist/
./hunkyard                                                # Git mode (auto-detect changed files)
./hunkyard test-plan.md                                   # Review specific file(s)
./hunkyard --no-open --port 3000 test-plan.md             # Headless on fixed port
```
</important>

<important if="you need to know what hunkyard subcommands do or are adding/modifying a CLI subcommand">

Subcommands are dispatched via `commandRegistry` in `cmd/hunkyard/cli_dispatch.go`, which also holds their help text. Anything not in the table falls through to `runReview`.

```
hunkyard                          # Review git changes (starts daemon, blocks for feedback)
hunkyard <file|dir> [...]         # Review specific files or directories (falls through to runReview)
hunkyard review [...]             # Explicit review invocation (same as default)
hunkyard live <url>               # Review a running web app in live mode (also: hunkyard <url>)
hunkyard preview <file.html>      # Review a local HTML file in preview mode (also: hunkyard <file.html>)
hunkyard stop [--all]             # Stop daemon for current directory; --all stops every daemon
hunkyard status [--json]          # Show review file path, daemon status, comment stats
hunkyard resume [--list | <id>]   # Pick a stored review to reopen (interactive list of ~/.hunkyard/reviews)
hunkyard cleanup [--days N] [--force]  # Delete stale review files from ~/.hunkyard/reviews/
hunkyard update [--check [--json]] [--to vX.Y.Z] [--yes]  # Install a release in place (release installs only; exit 2 elsewhere), then upgrade the preference store and refresh installed integrations
hunkyard _post-update --from V    # Internal: the new binary finishes an update (store upgrade, integrations)
hunkyard _release-info            # Internal: print release.json (version, store_format, reads_store_formats, notes_url)
hunkyard _update-check [--daily]  # Internal: refresh ~/.hunkyard/update-check.json and start installing a newer release (started detached, at most daily); --daily prints the release and rule pack updates left to install as JSON for the plugin
hunkyard inbox [--json]           # Every running and paused review on this machine (also served at /inbox by every daemon)
hunkyard telemetry on|off|status [--json]|summary [--days N]|export [--out FILE] [--days N]  # Opt-in local usage log; export bundles it into a .tar.gz to send by hand
hunkyard stats [--days N] [--json]  # Lifetime stats plus insights for the last N days (default 30; 0 = all time)
hunkyard pull [pr-number]         # Fetch GitHub PR comments into the review file (disabled in the local-only build)
hunkyard push [--dry-run] [--event <type>] [-m <msg>] [pr]  # Post review comments as a GitHub PR review (disabled in the local-only build)
hunkyard pr <num|url>             # Thin shim — forwards to `hunkyard review --pr <n>` (disabled in the local-only build)
hunkyard annotate --format <coverprofile|lcov|sarif|go-test-json> <file|->  # Import tool findings/coverage into the running review (replaces that tool's earlier findings)
hunkyard ask --session <id> --option A --option B [--allow-other] [--blocking] [--context path:line] <question>  # Ask the reviewer a decision; the answer comes back in the batch's "decisions"
hunkyard checklist --session <id> --file <path|->   # Give a live review an ordered list of screens to check; replaces the earlier list ([] clears it), and the batch's "review_checklist" says which were reviewed
hunkyard feedback await --session <id> --json      # Wait for published feedback (follows by default; run once in the background; ends with pending + next_command after --max-wait 9m or when stopped; --once = one bounded wait)
hunkyard feedback learn|ack --session <id> --batch <id> [--decisions FILE] --json  # Record preference decisions / acknowledge a batch
hunkyard comment <path>:<line[-end]> <body>         # Add a comment (no server needed)
hunkyard comment --selector <css> [--route <path>] <body>  # Pin a DOM element (live or HTML preview)
hunkyard comment --reply-to <id> [--resolve] <body> # Reply to a comment
hunkyard comment --json [--file <path>] [--author <name>]  # Bulk add comments from JSON (stdin or --file; - = stdin)
hunkyard config [--generate]      # Print resolved config (or starter template)
hunkyard install <agent>          # Install integration config for an AI tool (codex, claude or codex-plugin)
hunkyard install claude-tools     # Install the hunkyard-tools Claude Code plugin, or turn it back on (claude-statusline is its old name)
hunkyard tools [--json] | on|off TOOL [--host claude|codex]  # The tools of the hunkyard-tools plugins for Claude Code and Codex (cmd/hunkyard/claude_tools.go, codex_tools.go; Codex trusts its plugin by a hash of all its files, so integrations/codex-tools/hunkyard-tools must not change without need): yard and statusline are always on, copy is optional; install-hook, doctor and update install the plugin; the catalog and ~/.hunkyard/tools.json are in internal/tools, the screen in internal/toolstui; /hunkyard tools is its Claude Code twin, caught, like /hunkyard yard, before the skill sees it
hunkyard tools set [OPTION [VALUE | --clear]]  # User only: the options of the tools, which the screen edits too. The catalog in internal/tools/switches.go declares them (internal/tools/options.go), tools.json holds what differs from the default, and the plugin's switches.ts repeats the defaults of those it reads. An option that only matters with another names it in `Needs`, which hides it otherwise. A status line item needs an entry in `StatuslineItemChoices` (internal/tools/statusline.go) and in `items` (internal/statusline/items.go); anything slow goes through `Readings`, since Claude Code stops a status command that is still running when the next is due
hunkyard tools tests [COMMAND | --clear]  # User only: the command Tests after edits runs in this repository (internal/turntests); the preference hook refuses an agent that sets it
hunkyard tools on devils-advocate  # The agent interviews the user before it builds; the preference hook adds the instruction (internal/preferences/interview_cue.go), so it needs no plugin (Tool.IsInPreferenceHooks), and restate stays quiet while an interview is open
hunkyard tools notify [URL | --clear]  # User only: the chat webhook Notify posts to, saved after a test message; the screen of hunkyard tools asks for it too
hunkyard notify [--kind waiting|done|failed]  # Post the message on stdin (title line, then Markdown with "## " sections) to that webhook (internal/webhook; internal/notify is the desktop notification); the plugin's hooks/notify.ts tells Claude when to
hunkyard handoff [SESSION] [--to claude|codex] [--json]  # Write a session's requests, latest answers and changed files to ~/.hunkyard/handoffs (7 days) and print the command that continues in the other agent; never starts it (internal/handoff)
hunkyard undo [--json] | ID [--yes] [--json] | --clear  # What agents' shell commands changed in this repository, and putting it back; the undo tool records it (internal/undo) in a Git repository of its own under ~/.hunkyard/undo, never in the user's
hunkyard tools on review-requests  # User only: reviews pull requests when someone asks for the user's review on GitHub (internal/reviewrequests; Tool.IsScheduledJob: cron instead of a plugin). `_review-requests` polls through `gh` and updates one record per pull request; `_review-requests-worker` reviews one at a time in a private copy and sends the message. The only write to GitHub is a REQUEST_CHANGES review (post.go), and a test fails when another one appears. The agent runs in a Codex permission profile that shows only the copy, or as Claude with `--restricted` and only Read, Grep, Glob and Agent; `--restricted` is what keeps Claude in the copy, since a user's own settings can allow every path. Both are checked with a hidden file before each review. Never give it a token, a shell for Claude or a wider sandbox. A diff over 300 KB goes into files in the copy (patches.go) that the agent shares among subagents
hunkyard tools reviews [--json | --clear]  # Its records and the space they use; --clear is user only
hunkyard tools allow ID           # User only: let a call that a guard blocked through once (internal/denials); the guards are internal/commandguard and internal/secretguard, which read commands with internal/shellscript, as the preference guards do
hunkyard plan [...]               # Plan-file workflow
hunkyard plan-hook [--mode claude|codex]  # Internal hook used by agent plan flows
hunkyard doctor [--json] [--no-mouse]  # Setup menu: checks with fixes, agents, and every global setting (D in the Yard opens it); text without a terminal, exit 1 when something needs attention
hunkyard check                    # Report outdated or missing agent integrations (doctor is the full setup check)
hunkyard preferences list --json  # Rule inventory: rules, pending observations, suggestions, core load
hunkyard preferences list --scope global|repository [--repo-key K | --cwd DIR] --json  # Only the rules of one scope that can be polished, plus all repository keys
hunkyard preferences accept|pin|restore RULE_ID  # Curation an agent may run when the user asks
hunkyard preferences separate RULE_ID RULE_ID... | ignore OBSERVATION_ID | create --from OBSERVATION_ID --directive T --scope S --surface S... [--prefer T --avoid T]
hunkyard preferences create --directive T --scope S [--repo-key K | --cwd DIR] --surface S...  # A rule by hand, without an observation, as the Yard's n adds it
hunkyard preferences guard add|preview|test|list|remove ...  # Guards; preview tries a diff_check of your own on recent history and saves nothing. remove and add --script are user only
hunkyard preferences allow RULE_ID --once|--session ID  # User only: let a guarded action through once, or for one agent session (24h at most)
hunkyard preferences merge|resolve|edit|rescope|unpin ...  # User only, like retire: the hook refuses them from an agent
hunkyard yard [--no-mouse]        # Hunkyard in the terminal, opened on Today: reviews to open or resume, suggestions, rules learned lately; 4 opens Performance
hunkyard preferences learning on [--yes]|off [--forget]|status [--json]  # Rules chosen by similar judged prompts; on and off are user only
hunkyard preferences yard [--no-mouse]  # The same screen opened on Suggestions. Full-screen terminal Yard (Linux/macOS, interactive terminal); /yard is the Claude Code sidebar twin
hunkyard _serve                   # Internal: foreground server (used by daemon spawn)
hunkyard --version | -v           # Version
hunkyard help | --help | -h       # Show help
```
</important>

<important if="you are working with config files (~/.hunkyard.config.json or .hunkyard.config.json) or adding a config key">

A new `Config` key needs an entry in the settings table (`internal/config/settings.go`), which `hunkyard doctor` shows and edits, or in `FileOnlySettings`; a test fails otherwise.

Two-level JSON config files, merged (project overrides global):

- **Global**: `~/.hunkyard.config.json` — user-wide defaults
- **Project**: `.hunkyard.config.json` in repo root — per-project overrides

Config keys: `port`, `host`, `public_url`, `open_cmd`, `no_open`, `quiet`, `output`, `author`, `base_branch`, `ignore_patterns`, `auto_viewed_patterns`, `risk_patterns`, `default_markdown_view`, `agent_cmd`, `plan_approve_mode`, `cleanup_on_approve`, `notify_on_round_ready`, `disable_stats`, `no_integration_check`, `vcs`, `live_cookie`, `live_cookie_file`, `live_cdp_url`, `close_on_approve_after_ms`, `stale_review_days`, `idle_pause_minutes`, `preferences_maintenance`, `preferences_adviser`, `agent_models`, `preferences_delivery`, `preferences_rule_learning`, `restate_prompt_words`, `review_suggestions`, `telemetry`, `telemetry_model_requests`, `no_update_check`, `auto_update`, `prompts`, `hooks`.

- `base_branch` overrides auto-detected default branch (used as diff base in git mode, and by `hunkyard pull`/`hunkyard push`/`hunkyard comment`)
- `author` falls back to the configured VCS user name if not set
- `host`, `public_url`, `open_cmd`, `agent_cmd`, `plan_approve_mode`, `close_on_approve_after_ms`, `stale_review_days`, `idle_pause_minutes`, `preferences_maintenance`, `preferences_adviser`, `agent_models`, `preferences_delivery`, `preferences_rule_learning`, `restate_prompt_words`, `review_suggestions`, `telemetry`, `telemetry_model_requests`, `no_update_check`, and `auto_update` are **global config only**; project-level config cannot override (security — prevents malicious repos from hijacking the agent command, weakening Claude Code permissions, or forcing a reviewer's tab to auto-close, or shortening review retention for every project, or choosing which model runs and at what cost)
- `close_on_approve_after_ms` (default: unset/disabled) — auto-close the review tab N ms after Approve with no unresolved comments; negative values are treated as unset. Not included in `hunkyard config --generate` scaffolding.
- `cleanup_on_approve` (default: `true`) — auto-delete the review when the reviewer approves with no unresolved comments, once the agent has handled the approval. `feedback/` and `closed.json` stay
- `preferences_adviser` (default: unset) — `{"host", "model", "effort", "polish": {"model", "effort"}}` for the Preference Yard's auto resolve (and `polish` for its Polish action, on the same host). Unset host = first of `claude`, `codex` installed; an empty model or effort takes the job's default (auto resolve `claude-sonnet-5-5`/`gpt-6.2-sol` at `medium`, polish `claude-opus-5-5`/`gpt-6.2-sol` at `high`). An unknown host drops the setting and a bad model or effort falls back to its default, each with a stderr warning. The Yard's `M` picker writes them for both jobs, auto resolve only, or Polish only (`Switched` holds the rules); models, efforts and defaults live in `internal/config/preferences_adviser.go`. Separate from `preferences_maintenance`. Not included in `hunkyard config --generate` scaffolding.
- `agent_models` (default: unset) — `{"review_chat": {"claude", "codex"}, "rule_learning": {"claude", "codex"}}`: the model per agent for the review chat and for judging prompts (`internal/config/agent_models.go`). An invalid name falls back to its default with a stderr warning. Every model list reads `AdviserModels`; screens call `LoadCodexModels` first, which replaces the Codex names with those `codex debug models` offers. Claude Code cannot list its models, so add a new one to `AdviserModels` by hand. Global config only. Not included in `hunkyard config --generate` scaffolding.
- `preferences_delivery` (`"ranked"` | `"classic"`, default `"ranked"`) — how preference rules reach the agent. `ranked` sends a rule once per context and again after a compaction or clear; `classic` re-sends every rule a session has loaded on each prompt. Global config only. `HUNKYARD_PREFERENCES_DELIVERY` overrides it. Invalid values are ignored with a stderr warning. Not included in `hunkyard config --generate` scaffolding.
- `preferences_rule_learning` (default: unset) — `true` turns on rule learning: prompts are kept for 30 days in `<store data>/rule-learning`, the `rule-learning` job (`internal/preferences/learning_job.go`, twice a day, at most 200 model calls a day) has the user's own `claude` or `codex` judge which rules each needed, and prompts then get the rules similar prompts needed, with 25 standing rules in every context. Unset, `install-hook` asks once on a terminal (`preferences.OfferLearning`) and saves the answer; until then, and with `false`, a prompt gets the user's own rules its words match. Without rule learning no prompt brings prompt-tier pack rules: the agent gets an index of packs and topics at session start (and after a compaction) and reads them with `hunkyard preferences pack show NAME [--topic TOPIC]`. Global config only; the hook refuses `learning on|off` from an agent. Not included in `hunkyard config --generate` scaffolding.
- `restate_prompt_words` (default: `0` = off) — from this many typed words (up to 600), the UserPromptSubmit hook asks the agent to open with a numbered list of the requests it understood, in engineering terms, and the practice it will work by; the user's prompt is unchanged. Global config only. Not included in `hunkyard config --generate` scaffolding.
- `review_suggestions` (`"show"` | `"record"`, default unset = off) — after the agent pushes, the Stop hook shows the user one line with how many changed code lines of the branch they have not opened in Hunkyard, and what to type to read them; pushed UI files add a live review hint. `record` only counts it (`review_suggestion` telemetry event). While it is on, the daemon notes the changed lines per file each git review shows (`review-suggestions/branches.json` in the preference store). Global config only. Invalid values are ignored with a stderr warning. Not included in `hunkyard config --generate` scaffolding.
- `telemetry` (default: `false`) — global config only; a project value is ignored with a stderr warning. Opts in to the local usage log under `~/.hunkyard/telemetry/` (`events-YYYY-MM-DD.jsonl`, gzip after 7 days, deleted after 56; `internal/telemetry`). Events carry counts, hashed IDs, durations and enums, never prompts, code, comments, directives, paths or branch names (`TestTelemetryNeverRecordsContent` guards this). `HUNKYARD_TELEMETRY=1|0` overrides it and `HUNKYARD_TELEMETRY_DIR` moves the folder. Other processes rotate the files with the first event of each day; per-prompt and tool hooks never rotate, and the SessionStart hook does it at most once a day, gated by `telemetry/.last-sweep`. `hunkyard telemetry on|off` writes the key. Not included in `hunkyard config --generate` scaffolding.
- `telemetry_model_requests` (default: `false`) — global-only opt-in for the Codex `PostModelRequest` hook. Records attempt outcomes and allowlisted token counters when telemetry is enabled. Re-run `hunkyard preferences install-hook --host codex --json` to add or remove the handler.
- `idle_pause_minutes` (default: `30`) — minutes without review activity before the daemon pauses and frees its port; `0` disables pausing. `HUNKYARD_IDLE_PAUSE_MINUTES` overrides it. Not included in `hunkyard config --generate` scaffolding.
- `stale_review_days` (default: `14`) — age in days after which the background sweep started by `hunkyard review` / `hunkyard plan` deletes an untouched review; unset or non-positive values use the default. Not included in `hunkyard config --generate` scaffolding.
- `notify_on_round_ready` (default: `false`) — opt in to a desktop notification when a review round becomes ready for the human. On macOS, install `terminal-notifier` so the notification's click action opens the review URL; without it, clicking falls back to AppleScript `display notification`, which macOS attributes to Script Editor instead of the browser
- `no_update_check` (default: `false`) — global config only. Turns off the daily update check and notice (release installs, interactive commands on a terminal, never hooks, `_serve`, agent-facing commands, `--json` or CI). `HUNKYARD_NO_UPDATE_CHECK=1` does the same; the E2E fixtures set it. The check and `hunkyard update` use their own HTTPS client (`internal/selfupdate`) limited to `github.com`, `objects.githubusercontent.com` and `release-assets.githubusercontent.com`; the local-only process transport stays in force
- `auto_update` (default: `true`) — global config only. When the daily check finds a newer release, `selfupdate.CheckAndUpdate` starts `hunkyard update --yes` detached; never in CI, with `no_update_check`, or when the global config cannot be read. `HUNKYARD_AUTO_UPDATE=1|0` overrides it. After a failed install the notice stays. Not included in `hunkyard config --generate` scaffolding.
- `disable_stats` (default: `false`) — disable session stats recording to `~/.hunkyard/stats.json`
- `ignore_patterns` are unioned (global + project both apply); types: `*.ext`, `dir/`, `exact.file`, `path/*.ext`
- `auto_viewed_patterns` are unioned (global + project both apply); matched client-side against file paths and applied once to each file of a review to auto-mark it viewed (collapsed). No runtime default (empty). Plumbed through `/api/config` only — Go does no glob matching.
- `risk_patterns` are unioned (global + project both apply); extra path globs (`**` spans directories) that the overview's **By risk** file order treats as sensitive, added to built-in ones (`**/auth/**`, `**/*secret*`, `**/migrations/**`, …). Plumbed through `/api/config` only.
- `default_markdown_view` (`"diff"` | `"document"`, default unset = diff in git mode) — initial view for markdown files (Document/Diff toggle) in git mode. Project **overrides** global (scalar, not unioned). Invalid values are ignored with a stderr warning. No CLI flag. Plumbed through `/api/config` only.
- `vcs` selects the backend; `"git"` is the only value. Any other value is ignored with a stderr warning and git is used
- `live_cookie` / `live_cookie_file` forward session cookies to the upstream app in live mode (global or project; prefer gitignored `live_cookie_file` e.g. `.hunkyard/live-cookies.txt`). CLI: `hunkyard live --cookie`, `--cookie-file`
- `live_cdp_url` reuses cookies from a local Chrome DevTools endpoint (global or project). CLI: `hunkyard live --cdp-url`. Explicit `--cookie` values override CDP cookies with the same name.
- CLI flags override config file values
</important>

<important if="you are working with hunkyard pull, hunkyard push, or GitHub PR sync">

The local-only build rejects `pull`, `push`, `pr` and `--pr` (exit 2, "local-only build: … is unavailable"). The GitHub sync code is kept for a build that allows network access; change it only with that build in mind.

Requires `gh` CLI installed and authenticated.

- `hunkyard pull` fetches PR review comments (RIGHT-side only) and merges them into the review file, deduplicating by author+lines+body
- `hunkyard push` reads the review file and posts unresolved comments as a GitHub PR review
- `hunkyard push --dry-run` shows what would be posted without creating the review
- `hunkyard push --event approve` submits an approval; `--event request-changes` requests changes (default: `comment`)
- `hunkyard push -m 'message'` adds a review-level body message
- PR number auto-detected from current branch, or pass explicitly: `hunkyard pull 42`
- Any code path that imports comments from an external source (GitHub PR) into the local review file MUST dedup against local state first (`mergeGHComments` dedups by author+lines+body). Merging without it causes duplicate comments on repeated pull.
</important>

<important if="you are writing, running, or modifying Playwright E2E tests in test/e2e/">

The `test/e2e/` directory contains Playwright tests against a real compiled `hunkyard` binary — no mocking.

### Running

```bash
make e2e                                              # Full suite
cd test/e2e && npx playwright test tests/comments.spec.ts  # One file
cd test/e2e && npx playwright test --headed                # Visible browser
E2E_DEBUG=1 make e2e                                  # Enable video + trace capture on failure
make e2e-report                                       # View HTML report with screenshots
```

### Projects

Ten Playwright projects. Test naming convention determines which project runs which file:

| Project | Port | Fixture | Test glob |
| --- | --- | --- | --- |
| `git-mode` | 3123 | `setup-fixtures.sh` (git repo + feature branch) | `*.spec.ts` (excludes other suffixes) |
| `mobile` | 3123 (3131 under `run.sh`) | `setup-fixtures.sh` (reuses a git-mode fixture) at 375x812, `hasTouch: true` | `*.mobile.spec.ts` |
| `file-mode` | 3124 | `setup-fixtures-filemode.sh` (plain files, no git) | `*.filemode.spec.ts` |
| `single-file-mode` | 3125 | `setup-fixtures-singlefile.sh` (one markdown file) | `*.singlefile.spec.ts` |
| `multi-file-mode` | 3127 | `setup-fixtures-multifile.sh` (code + markdown files) | `*.multifile.spec.ts` |
| `range-mode` | 3128 | `setup-fixtures-range-mode.sh` (`--range A..B` stacked git) | `*.rangemode.spec.ts` |
| `live-mode` | 3129 | `setup-fixtures-livemode.sh` (Go upstream + hunkyard live; the proxy listens on 3130) | `*.livemode.spec.ts` |
| `perf` | 3134 | `setup-fixtures-perf.sh` (300 files + large markdown) | `*.perf.spec.ts` |
| `huge` | 3136 | `setup-fixtures-huge.sh` (~2,500 files; document taller than 2^22px) | `*.huge.spec.ts` |
| `bigtree` | 3138 | `setup-fixtures-bigtree.sh` (5,000 tracked, 300 untracked and 30,000 ignored files; 200 remote refs; served with code paths `src newpkg`) | `*.bigtree.spec.ts` |

The `mobile` project shares a git-mode fixture. `run.sh` runs git-mode as two shards on two fixtures (3123, 3131) and starts mobile on the 3131 fixture only after git shard 2/2 finishes, so the two never race on shared comment state (both `DELETE /api/comments` in `beforeEach`).

`run.sh` starts each project as soon as its own fixture answers `/api/session` (it fails fast if a fixture exits or isn't ready within `E2E_READY_TIMEOUT`, default 300s). Fixture scripts must use the `lib.sh` lifecycle helpers — `e2e_cleanup_install`, `e2e_cleanup_add <tmp dirs>`, `e2e_spawn` for helper servers, `e2e_serve "$HUNKYARD_BIN" _serve …` instead of `exec` — so a SIGTERM from `run.sh`/Playwright stops hunkyard and deletes the temp dirs. `e2e_export_fake_home` also sets `HUNKYARD_NO_INTEGRATION_CHECK=1`, `HUNKYARD_NO_UPDATE_CHECK=1` and `HUNKYARD_TELEMETRY=0`. Each `run.sh` project writes its screenshots and traces to `test-results/<name>/` (`git-1`, `mobile`, …), and `run.sh` merges their `.last-run.json` files so `make e2e-failed` reruns every failure. Generate fixture files with shell builtins or one `awk`, never a process per file (Git Bash on Windows makes each spawn ~20-50x slower). `perf` and `huge` fail on CI when a test only passes on retry (`failOnFlakyTests`). `auto-pause.spec.ts` (git-mode project) starts its own daemon with a 3-second idle time (`HUNKYARD_TEST_MODE=1` + `HUNKYARD_IDLE_PAUSE_SECONDS`), so the shared fixtures never pause.

CI runs E2E on PRs via `.github/workflows/test.yml`; a separate `coverage.yml` uploads unit coverage on push to `main`. Failed test artifacts are uploaded.

### Best practices

- **Never `waitForTimeout` / `setTimeout`** for state. Use auto-retrying assertions (`toPass()`, `toHaveClass()`, `toBeVisible()`). Sleep is OK only inside polling loops where you're already retrying.
- **Never `.count()` followed by `expect(count).toBe(N)`** — that's a snapshot. Use `await expect(locator).toHaveCount(N)` or wrap in `toPass()`.
- **Always import shared helpers from `./helpers`** (the file is `test/e2e/tests/helpers.ts`, plus `range-helpers.ts` for range-mode tests): `clearAllComments`, `loadPage`, `mdSection`, `goSection`, `jsSection`, `switchToDocumentView`, `dragBetween`, `clearFocus`, `addComment`, `getMdPath` (and `rangeFixture`, `ensureRangeFocus`, `ensureStackedFocus` from `range-helpers`). Don't redefine locally. Use `Page` types, not `any`.
- **Always call `clearAllComments(request)` in `beforeEach`** — server persists comments across tests. This calls `DELETE /api/comments` (bulk endpoint).
- **Markdown defaults**: git mode → diff view (call `switchToDocumentView()`); file mode → document view (no toggle).
- **Parallel execution**: projects run in parallel via shell. Within a project, tests run sequentially (`workers: 1`) — don't change this; they share server state.
- **Scroll before interact**: in file-mode (multiple files below the fold), call `scrollIntoViewIfNeeded()` before hover/click/drag.
- **CSS selectors**: check existing tests for class names (e.g. `.tree-comment-badge`, not `.tree-file-comments`).
</important>

<important if="you are modifying hunkyard pull, hunkyard push, GitHub PR comment sync, the review-file ↔ GitHub roundtrip, or anything in `github.go` / `pr_cache.go` / `pr_fetch_test.go` / `push_buckets.go` / `comment_cli.go` reply handling">

`roundtrip_integration_test.go` (build tag `e2e_github`) exercises the hunkyard ↔ GitHub PR roundtrip against a real sandbox PR. When modifying pull/push, GitHub-comment-bucket logic, reply posting, or `mergeGHComments*` dedup:

The local-only build rejects `hunkyard pull` and `hunkyard push`, so the suite passes only with a binary built without `localonly.Install()`.

1. Run: `make e2e-roundtrip` (or `./scripts/e2e-roundtrip.sh -run <TestName> -v` for one scenario)
2. Add new `TestRoundtrip_<Name>` scenarios for new state transitions — see `test/roundtrip/README.md` for authoring notes
3. If a scenario is currently `t.Skip`'d against an issue and your change fixes the underlying bug, REMOVE the skip and run the scenario

Requires `gh` authenticated and `HUNKYARD_ROUNDTRIP_REPO=<owner>/hunkyard-roundtrip-sandbox` exported. Each scenario opens-then-closes a real PR (~10-25s each, ~100s suite). Tests are local-only (build tag keeps them out of CI / default `go test ./...`).
</important>

<important if="you are adding or modifying HTTP API endpoints in server.go">

API routes are wrapped with `s.withReady` and return 503 until session init completes, except `/api/health`, `/api/shutdown`, `/api/owner/challenge`, `/api/inbox` and `/api/inbox/resume`. The list below covers the main ones; `internal/server/server.go` registers them all.

Session-scoped:

- `GET  /api/health` — liveness probe (no readiness gate; used for daemon health checks); `{status, browser_clients, api_version}` — bump `APIVersion` only for breaking HTTP API changes; missing `api_version` = 0
- `POST /api/shutdown?pid=<daemon pid>` - graceful stop, same path as SIGTERM; CLI-only (403 on `Sec-Fetch-Site`/`Origin`), 409 when `pid` is another daemon's (checked before readiness, so also during init)
- `GET  /api/session` — session metadata
- `GET  /api/config` — `{version, installation_source, ...}`
- `GET  /api/review-cycle` — review-cycle metadata (round number, edits-since-last)
- `POST /api/finish` — write review file, return prompt for agent
- `GET  /api/events` — SSE stream (file-changed, edit-detected, review-stale, paused, server-shutdown)
- `GET  /api/wait-for-event` — long-poll until finish (used by `hunkyard` daemon mode)
- `POST /api/round-complete` — agent signals all edits done; triggers new round
- `POST /api/activity` — the page reports reviewer activity (throttled), which postpones the idle pause
- `POST /api/refresh` — reload the working tree against the current base after `review-stale` (the Refresh banner)
- `…/api/focus` — set/clear focus (file or range scope)
- `…/api/picker` — file-picker UI backend
- `POST /api/agent/request` — send comment to configured `agent_cmd`
- `GET  /api/branches` — list local branches (for base-branch picker)
- `GET|POST /api/base-branch` — read/update active base branch
- `GET  /api/commits` — list commits between base ref and HEAD (git mode only)
- `GET  /api/files/list` — list session files (lighter than `/api/session`)
- `POST /api/feedback/ask` — owner-only: add a decision request (`hunkyard ask`)
- `PUT  /api/feedback/checklist` — owner-only: replace the live review's checklist (`hunkyard checklist`); 409 outside live reviews
- `GET /api/decisions`, `PUT /api/decisions/{id}` — list decision requests; answer one (`{chosen}`, `{text}` or `{dismiss:true}`, same-origin page only)
- `GET /inbox`, `GET /api/inbox` — review inbox page and its list (no session needed); `POST /api/inbox/resume {key}` restarts a paused review (same-origin page only); `GET /api/inbox/state` — this daemon's round, open comments and agent state
- `GET|POST /api/annotations` — tool marks per tool (GET); replace one tool's findings and marks (POST `{tool, findings, marks}`, 10MB limit), used by `hunkyard annotate`
- `GET  /api/files/comments` — every file's visible comments keyed by path (`?round=N` in files mode); one request instead of one per file
- `GET|POST /api/comments` — list/add review-level comments
- `PUT|DELETE /api/review-comment/{id}` (and `/replies[/{rid}]`, `/resolve`) — review-comment CRUD
- `POST /api/review-comment/{id}/restore` (and `/replies/{rid}/restore`) — undo a delete; 404 once it is not restorable

File-scoped (require `?path=X`):

- `GET  /api/file?path=X` — file content + metadata
- `GET  /api/file/diff?path=X` — diff hunks (git diff for code; inter-round diff for markdown)
- `GET  /api/file/impact?path=X` — callers and tests of the symbols the file's diff defines or removes (git mode; `git grep` text matches, capped, cached per file version; 404 outside git mode)
- `GET  /api/file/image?path=X&side=base|head` — one side of a changed image (png/jpg/gif/webp, 10MB cap; 404 for a side the file lacks, 415 for non-image bytes, 403 to other sites)
- `GET|POST /api/file/comments?path=X` — list/add comments (10MB body limit on POST)
- `PUT|DELETE /api/comment/{id}?path=X` — update or delete (10MB body limit on PUT)
- `POST|PUT|DELETE /api/comment/{id}/replies[/{rid}]?path=X` — reply CRUD
- `POST /api/comment/{id}/restore?path=X` (and `/replies/{rid}/restore`) — undo a delete. Deletions are restorable, in memory, until the next round, a comment reset or daemon exit; a deleted pin's screenshots stay on disk until then
- `PUT /api/comment/{id}/resolve?path=X` — set resolved state
- `PUT /api/comment/{id}/verdict?path=X` — `{"verdict":"confirmed"|"dismissed"}` on a rule-check comment (409 for other comments); records rule evidence

Static: `GET /files/<path>` — serve files from repo root (path traversal protected). `GET /` — embedded frontend assets.
</important>

<important if="you are modifying server security, request handling, or path-validation logic">

- Server binds to `0.0.0.0:5000` by default for Docker port forwarding. Use `--host 127.0.0.1` or `HUNKYARD_HOST=127.0.0.1` to restrict listening, including when resuming a stopped review. A global config that exists but cannot be read or parsed makes the default `127.0.0.1` (`LoadConfig`). `HUNKYARD_ALLOW_UNAUTHENTICATED_NETWORK=0` refuses non-loopback binding unless the CLI allow flag overrides it. Project config cannot change the listen host or network permission. Publish Docker ports with `-p 127.0.0.1:port:port` because the browser API is unauthenticated.
- State-changing requests (POST/PUT/PATCH/DELETE) from another origin's page are rejected (CSRF defense). `sourceOf` (`request_origin.go`) decides by `Sec-Fetch-Site`, and by `Origin` against `Host` when that header is missing, because browsers send it only to HTTPS and loopback addresses; a plain HTTP reverse proxy must therefore pass on `Host`. The live proxy decides the same way whether to add the configured cookies (`fromAnotherSite`, `internal/live/proxy.go`). A request with neither header is the CLI, curl or an agent and is allowed; page-only actions (inbox resume, discussion, decisions, verdicts) require proof of the review page. Complements `hostAllowed` (DNS-rebinding); does not authenticate network clients.
- `/files/` validates paths, blocks `..` traversal, verifies resolved path stays within repo root
- Body size: 10MB for comments via `http.MaxBytesReader`
- HTTP server: `ReadTimeout: 15s`, `IdleTimeout: 60s` (no `WriteTimeout` — SSE needs open connections)
- Comment renderer uses `html: true` then DOMPurify with a pinned GitHub-compatible allowlist (`web/comment-html.js`) before `innerHTML` — never trust raw comment HTML
- Document renderer uses `html: true` intentionally (reviewing local files)
</important>

<important if="you are modifying web/ — app.js, style.css, theme.css, or index.html">

Frontend split: `index.html` (HTML shell), `app.js` (code-review page), `live-mode*.js` (live mode), `hunkyard-*.js` (shared modules, see `.claude/rules/frontend-architecture.md`), `style.css` (layout/components), `theme.css` (theme variables).

### Multi-file state model

Three top-level globals in `app.js`: `session` (mode, branch, base_ref, review_round, files), `files` (per-file render state with comments, lineBlocks), `activeForms` (multiple comment forms can be open simultaneously). See top of `app.js` for shapes.

### Source line mapping (markdown)

1. Parse with `markdown-it` to get tokens with `token.map` (source line ranges)
2. `buildLineBlocks()` dispatches to per-token-type handlers: `handleFenceToken`, `handleListToken`, `handleTableToken`, `handleBlockquoteToken`
3. Container tokens (lists, tables, blockquotes) are drilled into — each item/row/child becomes its own block
4. Code blocks (`fence` tokens) split into per-line blocks, highlighted by Shiki (`hunkyard-code-highlight.js`; grammars tokenized in Pierre's worker pool while the file loads)
5. Each block gets a gutter entry with its source line number(s)
6. Comments are keyed by `end_line` and displayed after their referenced block

### Diff rendering (code files)

`@pierre/diffs` renders every diff and code file (`web/hunkyard-pierre-view.js` wraps CodeView, `web/hunkyard-pierre-adapter.js` maps Hunkyard's model). Pierre's DOM lives in open shadow roots: lines are `[data-line]`, gutters `[data-column-number]`, the hover `+` is `[data-utility-button]`. Hunkyard content (header, comment cards, forms, rendered documents) is light-DOM annotations. Don't reach into the shadow DOM except through the existing helpers (selection, quote highlights, line tints).

### Known complexities

- `markdown-it` token.map quirks: last list item often claims a trailing blank line — code trims trailing blank lines from item ranges.
- Table separators (`|---|---|`): not in tokens, appear as gap lines. Detected via regex and hidden with CSS.
- Table rows remain separate source blocks for comments. Document view groups
  them into one native auto-layout `<table>`; rendered diff paths retain
  standalone row HTML as a compatibility fallback.
- CodeView virtualizes the file list: an off-screen file has no DOM. Navigate through `pierreView.scrollToFile/scrollToLine` (or the tree) rather than assuming a file's elements exist. Only a mounted rendered document keeps the classic `#file-section-<path>` wrapper.
- E2E: act on Pierre lines through the helpers (`hoverLine`, `openLineComment`, `revealFile`); they scroll the line into view and settle first.
</important>

<important if="you are changing any agent-*.js, hunkyard-agent.js, or agent-marker.css in web/">

These files are the scripts hunkyard injects into live/preview iframes — the canonical set + order is `AgentScriptFiles` in `internal/server/server.go`, plus `agent-marker.css` (served at `/agent-marker.css`).
</important>

<important if="you are adding CSS variables or modifying theme.css">

Header has a 3-button theme pill (System / Light / Dark):

- No `data-theme` attribute → system preference via `prefers-color-scheme`
- `data-theme="light"` / `data-theme="dark"` → explicit override
- CSS vars are set in `:root` (dark fallback), `@media (prefers-color-scheme: light) html:not([data-theme])`, `[data-theme="dark"]`, and `[data-theme="light"]` blocks. **Define every new variable in all four blocks.**
- Theme choice persisted via `hunkyard-settings` cookie (`theme` key, `"system"` | `"light"` | `"dark"`).
- Use CSS custom properties from `theme.css` for all colors. Never hardcode hex values.
</important>

<important if="you are modifying multi-round logic, round-complete, or finish handling">

When the agent runs `hunkyard` again (or calls `POST /api/round-complete`):

- **Markdown files**: snapshot content, carry forward unresolved comments, re-read from disk
- **Code files**: re-run git diff against base ref to get updated hunks
- **File list**: re-run `ChangedFiles()` to detect new/removed files
- Waiting modal shows live count of file edits while the agent works
- The header Round diff toggle (and the Diff toggle for markdown in git mode) shows inter-round changes
</important>

<important if="you are modifying daemon spawning, session lookup, or ~/.hunkyard/sessions/">

`hunkyard` manages a background daemon for seamless multi-round reviews:

1. **First `hunkyard`**: starts background daemon (`hunkyard _serve`), opens browser, blocks for feedback
2. **Subsequent `hunkyard`**: connects to existing daemon (same cwd + args), signals round-complete, blocks
3. **`hunkyard plan.md`**: looks up daemon by hash(cwd + "plan.md") — reuses if alive, starts new if dead
4. **Ctrl+C**: kills the daemon the client started
5. **`hunkyard stop`**: stops daemon for current cwd; `hunkyard stop --all` stops every daemon. Both ask for a graceful stop via `POST /api/shutdown` first and fall back to signals
6. **Approve**: the daemon ends itself after an approval (`internal/server/approval_close.go`), whether or not a client is attached. The approval batch is delivered and handled through the daemon first, so it closes 5 seconds after the owner's last feedback request once every batch is acknowledged, or 2 minutes after the approval (or the owner's last request) when nobody handles it; an unacknowledged approval stays queued on disk, and `hunkyard --session <id>` reopens the review to deliver it and closes again once it is acknowledged. A new round requested before the close keeps the daemon running. Open comments do not keep it running (Approve is already refused while a blocking comment is open). Before it stops it writes `closed.json` (closing time, cwd, CLI args) in the review folder, so `hunkyard --session <id>` can reopen a review that has no `review.json` (no comments); a restarted daemon removes it. On exit it sends SSE `server-shutdown`, writes the review, removes its session file, and only then applies `cleanup_on_approve`, under the session lock, only if no other daemon took the key over, and only when the approval left no unresolved comments. `feedback await` on a review closed this way prints `{"status":"closed","approved":true,"pending":N}` (with `command` when an approval is still queued). The client path (`stopDaemonOnApproval`: `POST /api/shutdown`, wait for exit, then the same cleanup) is unchanged for clients that learn of an approval; in the local-only build no client does. A stopping daemon can still write the review, so never remove it earlier
7. **Lifetime**: daemon runs until approved (see 6), killed (Ctrl+C, `hunkyard stop`, or SIGINT/SIGTERM/SIGHUP), or paused. After `idle_pause_minutes` (default 30) with no activity it pauses: it sends SSE `paused` to open tabs, writes `paused.json` (port, host, cwd, CLI args) in the review folder, and exits, freeing the port. Activity is any non-GET API request, `POST /api/activity` from the page, an external write to the review file, or an agent turn reported by the preference hooks; nothing pauses mid-request or mid-round, or during an agent turn. `hunkyard --session <id>` resumes on the recorded port when it is free (an explicit `--port`/`--host` or `HUNKYARD_PORT`/`HUNKYARD_HOST` wins), and the open tab reconnects by itself. `feedback await` waits through a pause; `feedback await --once` prints `{"status":"paused"}`. `hunkyard status` and `hunkyard resume --list` show paused reviews, and `hunkyard stop` clears the marker.

### Deferred initialization & readiness

The daemon signals readiness (via OS pipe) as soon as the HTTP port is bound, but session init (git, file reads) continues in the background. Until `SetSession()` is called, most endpoints return **503 Service Unavailable**.

**Any client connecting to a daemon must poll `/api/session` until it stops returning 503 before calling other endpoints.** See `runReviewClient` and `runReviewClientRaw` for the canonical readiness loop. Skipping this poll causes races where endpoints return 503, and error-fallback paths may silently allow/approve when they shouldn't.

### Session registry

Daemon state in `~/.hunkyard/sessions/`, one file per session.
- Git mode (no args): `sha256(cwd + "\0" + branch)[:12]`
- File mode (args present): `sha256(cwd + "\0" + args...)[:12]` (branch excluded — file reviews aren't branch-dependent)

Session file: `{"pid", "port", "cwd", "args", "branch", "review_path", "started_at"}`. Review data lives at `~/.hunkyard/reviews/<key>/review.json` (same key).

`hunkyard _serve` runs the server in foreground (used by daemon spawning, not user-facing).

### Resuming a dead session

The session file is deleted as soon as its daemon dies, so a stopped session can only be found through its review folder. `review.json` therefore records `cwd` alongside `cli_args`: the session key is a hash of the cwd, so the directory cannot be recovered from the key. `hunkyard resume` lists the folders under `~/.hunkyard/reviews/` and hands the chosen key to `hunkyard --session <id>`, which rebuilds the `_serve` argv (`daemonArgsForReconnect`) and respawns the daemon in the recorded directory via `StartDaemonInDir`. Reviews written before the `cwd` field existed resume in the current directory, as they always did.
</important>

<important if="you are reviewing code or evaluating audit findings for this project">

Calibrate against the tool's actual scale before flagging issues. False-positive filters:

- **"Real problem at this scale?"** Localhost-only, single-user CLI. Patterns that matter for cloud services (context propagation, map-based lookups, connection pooling) often don't apply. Typical sessions: 5–50 files, <50 comments.
- **"Does the execution model make this possible?"** JavaScript is single-threaded — there are no race conditions between synchronous scope assignments and async fetches. Verify the threading model before claiming races.
- **"Realistic inputs?"** Markdown files can be 10,000+ lines (AI-generated plans) — perf concerns for large markdown are legitimate. Perf concerns for file lists or comment lists are not.
- **"Simpler than the duplication?"** For a single-file vanilla JS app and a flat Go CLI, inline code is often clearer than extracted helpers. Don't abstract for fewer than 3 call sites.

Project-specific calibration:

- **Unexport what isn't needed.** Code lives in `internal/` packages. Export a function or type only when another package needs it.
- **Don't add `context.Context` to local git operations.** All git commands here are read-only local ops (diff, status, log, rev-parse). They complete in milliseconds and don't touch the network. The one path that benefits from context (`FileDiffUnifiedCtx` for lazy loading) already has it.
- **O(n) scans over file lists are fine.** A linear scan of `fileByPathLocked` is nanoseconds. Don't add map indices unless profiling shows a real bottleneck.
- **Mechanical duplication can be OK.** Comment CRUD (review vs file-scoped) is structurally identical but stable. Don't abstract stable boilerplate unless adding new operations would grow the duplication.
- **Don't fight browser built-ins.** `EventSource` auto-reconnects natively. `<details>`/`<summary>` handles keyboard natively. Don't reimplement.
</important>

<important if="you are about to claim work is complete — pre-completion checklist">

These issues recur in AI-generated code for this project. Only items NOT caught by automated tooling (golangci-lint, ESLint, Stylelint, axe-core) are listed.

### Go backend
1. Forgetting to clear review-level comments when clearing file comments
2. Missing fields in struct construction (silent data loss)
3. Creating wrapper functions that just delegate
4. Inline reimplementation of existing helper functions
5. Mixing `git status --porcelain` and `git diff --name-status` inconsistently
6. Not validating daemon health check response body

### Frontend JS
1. Missing `aria-label` on icon-only buttons (axe-core catches in E2E, but prevent at source)
2. Not checking `response.ok` after `fetch()`
3. Not resetting navigation state on context changes
4. SSE handlers re-fetching more data than changed
5. Async operations without dedup guards when triggerable from multiple sources
6. `.remove()` on elements with CSS exit animations (use animationend)

### Frontend CSS
1. Not defining new CSS variables in all 4 theme blocks
2. Leaving dead selectors after renaming CSS classes or DOM IDs
3. Referencing undefined CSS variables (check-css-vars.sh catches in pre-commit)
</important>

<important if="you are compacting context or summarizing this session">

Always preserve:
- The list of files modified in this session
- Any unresolved review comments or hunkyard feedback
- The current phase of any multi-phase workflow (review, ship, audit)
- Which worktree you're working in
</important>
