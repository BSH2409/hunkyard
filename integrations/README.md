# Hunkyard Integrations

Files that connect Claude Code and Codex to Hunkyard: a skill for browser reviews and coding preferences, hooks that deliver your rules and check commits, and optional Claude Code panes.

You need the `hunkyard` binary on your PATH first (see the [main README](../README.md)). `hunkyard doctor` then installs and checks the skill, the hooks and Hunkyard tools from one menu.

**Which do I need?**

- Claude Code, installed user-wide and kept up to date: use the plugin from the Claude Code plugin marketplace. It adds the same skill as `hunkyard install claude-code`.
- To register Hunkyard as a local Codex plugin, run `hunkyard install codex-plugin`.
- Your rules in every session, guards and rule checks: `hunkyard preferences install-hook --host claude` (or `codex`).
- Curate rules: `hunkyard yard` in a terminal, or the [`hunkyard-yard` mod](./claude-code-yard/README.md) in a Claude Code pane.
- Yard sidebar, animated status line, updates and an optional copy button for Claude Code: installed with the hooks, listed by `hunkyard tools` ([details](../docs/guide.md#hunkyard-tools)).
- Skill only: `hunkyard install claude-code` or `hunkyard install codex` adds the skill, and you ask for a review with `/hunkyard` (or `$hunkyard` in Codex).

## Quick install

```bash
hunkyard install <tool>     # Install for a specific tool in the current project
hunkyard install all        # Install the skill for Claude Code and Codex
```

Safe to re-run. Existing files are skipped (use `--force` to overwrite).

**Global install**: run `hunkyard install --global <tool>` from any folder. The integration is then available across all projects without per-project setup. Each tool reads from its own global path; `hunkyard install` routes the files to the right place automatically.

| Tool | Install command | Project destination | Global destination |
|------|----------------|---------------------|--------------------|
| Claude Code | `hunkyard install claude-code` | `.claude/skills/hunkyard/` | `~/.claude/skills/hunkyard/` |
| Codex | `hunkyard install codex` | `.agents/skills/hunkyard/` | `~/.agents/skills/hunkyard/` |
| Codex plugin | `hunkyard install codex-plugin` | loose skills + marketplace + `plugins/hunkyard/` | `~/.agents/` + `~/.codex/plugins/hunkyard/` |

## Recommended skills

These optional skills complement Hunkyard's review workflow. The **Skills to apply**
box lists skills offered by the launching agent. Recommendations the agent has
not offered appear disabled. Install a skill and start a new review with an agent
that has it available to select it.

- **[Superpowers](https://github.com/obra/superpowers)** provides workflows for planning, implementation, debugging, and code review.
- **[Naming Analyzer](https://github.com/softaworks/agent-toolkit/tree/main/skills/naming-analyzer)** reviews identifiers for clear, consistent names. The version used in Hunkyard development has local customizations.
- **[Impeccable](https://github.com/pbakaus/impeccable)** helps audit and refine frontend design, accessibility, and responsive behavior.

Follow each external project's installation instructions for your agent.

## Plugin marketplace (Claude Code)

Install the plugin from the marketplace to get the skills user-wide, with updates through `claude plugin update`. This gives you:
- A `/hunkyard` slash command for the review loop
- The same skill for saving, finding and tidying [coding preferences](../docs/guide.md#go-backed-coding-preferences)

The plugin has no hooks and needs the `hunkyard` binary on your `PATH`. See [`claude-code/README.md`](./claude-code/README.md) for what it runs and writes.

```
claude plugin marketplace add BSH2409/hunkyard
claude plugin install hunkyard@hunkyard
```

The marketplace manifest lives at the repo root (`.claude-plugin/marketplace.json`) and points to the plugin files in `integrations/claude-code/`.

### `hunkyard install` vs plugin marketplace

| | `hunkyard install claude-code` | Plugin marketplace |
|---|---|---|
| **Scope** | Per-project (committed to repo), or user-wide with `hunkyard install --global claude-code` | User-wide |
| **What's installed** | The `hunkyard` skill | The `hunkyard` skill |
| **Updates** | User-wide: `hunkyard update` refreshes it. Per project: re-run with `--force` | `claude plugin update hunkyard@hunkyard` |
| **Good for** | Teams - everyone gets the integration when they clone | Individual users - works across all projects |
| **Setup** | Run once per project | Install once, works everywhere |

Both give you the `hunkyard` skill: the `/hunkyard` review loop and coding preferences. Neither adds a plan-mode hook; to review plans automatically, add the hook yourself as described below.

## Claude Code plan approval mode

Hunkyard can review a plan when Claude Code leaves plan mode, through a
`PermissionRequest` hook on `ExitPlanMode`. Neither the plugin nor
`hunkyard install claude-code` adds it. To use it, add it to
`~/.claude/settings.json`:

```json
{
  "hooks": {
    "PermissionRequest": [
      {
        "matcher": "ExitPlanMode",
        "hooks": [
          { "type": "command", "command": "hunkyard plan-hook", "timeout": 3600 }
        ]
      }
    ]
  }
}
```

`timeout` is in seconds; the hook waits while you review, so allow as long as
a review takes. By default, approving in Hunkyard allows the plan exit and
leaves Claude Code to restore its existing permission mode. To choose the mode
deterministically, set `plan_approve_mode` in your global Hunkyard config:

```json
{
  "plan_approve_mode": "acceptEdits"
}
```

Disable automatic plan review per shell or globally with
`export HUNKYARD_PLAN_REVIEW=off`. This only disables the plan-exit hook; manually
running `hunkyard plan` still opens a review.

Supported values are `default`, `manual`, `acceptEdits`, `plan`, `auto`,
`dontAsk`, and `bypassPermissions`. The `manual` alias requires Claude Code
2.1.200 or newer. On approval, Hunkyard returns Claude Code's documented
`decision.updatedPermissions` entry:

```json
{
  "type": "setMode",
  "mode": "acceptEdits",
  "destination": "session"
}
```

`destination: "session"` keeps the change in memory for the current Claude Code
session only. The setting is global-only (`~/.hunkyard.config.json`); a repository's
`.hunkyard.config.json` cannot change your permission policy. Unset preserves the
default hook behavior, and invalid values are ignored with a warning.

The hook approval and mode switch do not override matching deny or ask rules.
Claude Code can also disable `auto` through `permissions.disableAutoMode`.
`bypassPermissions` is intentionally dangerous and should only be used in an
isolated environment. Claude Code applies it only when the session started with
bypass mode available (for example `--allow-dangerously-skip-permissions` or
`--dangerously-skip-permissions`) and managed settings have not disabled it;
otherwise Claude Code treats the update as a no-op.

## Codex plugin

The local Codex plugin bundles the `hunkyard` skill.

- A `$hunkyard` skill for the review loop (plus loose copies under `.agents/skills/` so bare `$hunkyard` works even outside the plugin)
- The same skill for local coding preferences

```bash
hunkyard install --global codex-plugin   # global (recommended)
hunkyard install codex-plugin            # per-project (commit plugins/hunkyard/ for the whole team)
```

`hunkyard install codex-plugin` registers the plugin in a local Codex marketplace (`.agents/plugins/marketplace.json` or `~/.agents/plugins/marketplace.json`), copies plugin files to `plugins/hunkyard/` (project) or `~/.codex/plugins/hunkyard/` (global), enables the plugin in `${CODEX_HOME:-~/.codex}/config.toml`, and turns on `features.plugins`, `features.hooks`, and `features.plugin_hooks`.

Plugin source files live in `integrations/codex/plugin/hunkyard/`. For plans, ask Codex to save the plan to a Markdown file and open that file with `$hunkyard`. See the [Codex integration guide](./codex/README.md) for installation options and the OpenAI directory package.

## Invocation policy

The interactive `hunkyard` review cycle is wording-gated, not hard-disabled.
Skill descriptions and workflow docs tell agents to launch Hunkyard only when the
user invokes the platform command (`/hunkyard` in Claude Code, `$hunkyard` in Codex)
or directly asks to use Hunkyard. A normal
request to review code, a plan, a diff, a PR, or a page does not count.

The skill also loads when the user corrects the work or states a convention, to save
it as a preference. That never opens a review.

The skill starts reviews on request. To review an in-chat plan in Codex, save it to a file first. In Claude Code, a plan hook you add to your own settings can open a review when Claude leaves plan mode.

## What these do

All integrations follow the same pattern:

1. **Pick the review target** - current git changes by default, or an explicit file, plan, PR, or commit range when the user names one
2. **Launch Hunkyard** - the agent runs the matching `hunkyard` command to open the review in your browser
3. **Address feedback** - after review, the agent reads the review file to find your inline comments and revises the target
4. **Continue the review loop** - the agent reruns the printed next-round command until you finish with no unresolved comments

Each integration also teaches the agent about:
- **`hunkyard comment`** - leave inline review comments programmatically without opening the browser
- **review file format** - how to read comments, resolve them with threaded replies

## Next steps

- Something here out of date? [Open an issue](https://github.com/BSH2409/hunkyard/issues). Include the tool, its version and the command you ran.
