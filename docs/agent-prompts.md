# Agent prompts

Finish templates are your own instructions for the agent, written as Go `text/template` files.

> **Reviews do not use these templates in this build.** When you submit, the agent receives the feedback batch with a `next_command` and an `instruction` (see [agent feedback delivery](agent-feedback.md)). Hunkyard still finds the templates and asks you to trust a project that has them. To run something on submit, use [command hooks](agent-hooks.md).

## When hooks fire

| Hook | Fires when |
| ---- | ---------- |
| `on_finish_unresolved` | Submit with **Comment** or **Request changes** (fallback for all modes) |
| `on_finish_unresolved:files` | Unresolved finish - single-file or plan review |
| `on_finish_unresolved:diff` | Unresolved finish - branch / PR / range review |
| `on_finish_unresolved:live` | Unresolved finish - live URL review |
| `on_finish_unresolved:preview` | Unresolved finish - static HTML preview |
| `on_finish_approved` | Submit with **Approve** (fallback) |
| `on_finish_approved:files` / `:diff` / `:live` / `:preview` | Mode-specific approve hooks |

Resolution order for e.g. `on_finish_unresolved` in a PR review:

1. `on_finish_unresolved:diff` (if set)
2. `on_finish_unresolved` (fallback)

Internally, git branch/PR/range reviews use mode `diff`; plan and file-based reviews use `files`.

## Configuration

**Global:** `~/.hunkyard.config.json` and/or `~/.hunkyard/prompts/`  
**Project:** `.hunkyard.config.json` and/or `.hunkyard/prompts/` in the repo root (committable, team-shared)

### How paths are resolved

**Precedence** for each hook (e.g. `on_finish_unresolved` in a PR review):

1. **Project** `.hunkyard.config.json` `prompts` entry (mode-specific key, then generic)
2. **Global** `~/.hunkyard.config.json` `prompts` entry (same fallback order)
3. **Project** conventional file under `.hunkyard/prompts/` (e.g. `on_finish_unresolved.diff.md`, then `on_finish_unresolved.md`)
4. **Global** conventional file under `~/.hunkyard/prompts/` (same naming)
5. **Stock Hunkyard** built-in defaults (when nothing above matches)

Config `file:` paths and conventional filenames both use `.` instead of `:` for mode suffixes (`on_finish_unresolved:diff` → `on_finish_unresolved.diff.md`).

You do **not** need a `prompts` map entry when the file already lives at the conventional path. Install stock templates the same way as agent integrations:

- **Global:** `cd ~ && hunkyard install prompts` → copies to `~/.hunkyard/prompts/`
- **Project:** from your repo root, `hunkyard install prompts` → copies to `.hunkyard/prompts/`

Or copy manually from [`integrations/prompts/`](../integrations/prompts/). Hunkyard picks them up automatically (project beats global).

Explicit `prompts` config still wins over conventional files and is useful for non-standard paths or `inline:` overrides.

| Config key | Typical project path |
| ---------- | -------------------- |
| `on_finish_unresolved` | `.hunkyard/prompts/on_finish_unresolved.md` |
| `on_finish_unresolved:diff` | `.hunkyard/prompts/on_finish_unresolved.diff.md` |
| `on_finish_approved` | `.hunkyard/prompts/on_finish_approved.md` |
| `on_finish_approved:files` | `.hunkyard/prompts/on_finish_approved.files.md` |

`agent_cmd` stays global-only; `prompts` is allowed in project config.

### Shipped templates

| Path | Purpose |
| ---- | ------- |
| [`integrations/prompts/on_finish_approved.md`](../integrations/prompts/on_finish_approved.md) | Stock approve message |
| [`integrations/prompts/on_finish_unresolved.md`](../integrations/prompts/on_finish_unresolved.md) | Stock unresolved finish (count, embedded comments, actions, reconnect) |
| [`integrations/prompts/examples/`](../integrations/prompts/examples/) | Optional playbooks (large-PR batching, AGENTS.md extraction, etc.) |

### Install command

| Command | Copies |
| ------- | ------ |
| `hunkyard install prompts` | `on_finish_approved.md` + `on_finish_unresolved.md` |

Run from `$HOME` to install to
`~/.hunkyard/prompts/`, or from a repo root to install to `.hunkyard/prompts/`. Pass
`--force` to overwrite an existing file.

### Value forms

| Form | Example | Use |
| ---- | ------- | --- |
| `inline:…` | `"inline:Reply only, no code changes."` | Single-line overrides |
| `file:…` | `"file:.hunkyard/prompts/on_finish_approved.md"` | Multiline markdown playbooks (preferred) |

`inline:` values must be one line in JSON. Use `file:` for multiline templates.

### Example project config

```json
{
  "prompts": {
    "on_finish_approved": "file:.hunkyard/prompts/on_finish_approved.md",
    "on_finish_unresolved": "file:.hunkyard/prompts/on_finish_unresolved.md",
    "on_finish_unresolved:diff": "file:.hunkyard/prompts/on_finish_unresolved.diff.md"
  }
}
```

## Template variables

Templates receive these variables (snake_case in templates):

| Variable | Description |
| -------- | ----------- |
| `{{.review_path}}` | Path to the review JSON file |
| `{{.comments_cmd}}` | Command to retrieve unresolved comments only - `hunkyard comments --json '…'` |
| `{{.comments_all_cmd}}` | All comments - `hunkyard comments --json --all '…'` |
| `{{.next_round_cmd}}` | Command to start the next round (`hunkyard`, `hunkyard --session …`, `hunkyard plan …`). Empty when a plan hook started the round |
| `{{.plan_hook}}` | Set when a plan hook is waiting on the review: `plan_mode` (agent exits plan mode again) or `codex` (agent ends its turn with the plan). Empty otherwise |
| `{{.session_key}}` | Daemon session key |
| `{{.mode}}` | `files`, `diff`, `live`, or `preview` |
| `{{.unresolved_count}}` | Open comments at finish time |
| `{{.total_count}}` | Total comments in the session |
| `{{.files_with_comments}}` | List of file paths with unresolved comments |
| `{{.plan_slug}}` | Plan slug when reviewing a plan file |
| `{{.comments_unresolved_json}}` | JSON array of unresolved comments (threads where `resolved` is false) - stock unresolved finish embeds this in stdout |
| `{{.comments_json}}` | JSON array of **all** comments in the session (resolved and unresolved) |
| `{{.session_stats.duration_seconds}}` | Session duration (when available) |
| `{{.session_stats.files_reviewed}}` | Files reviewed |
| `{{.session_stats.comments_submitted}}` | Comments you submitted |

**Conditionals:** [Go `text/template` syntax](https://pkg.go.dev/text/template), e.g. `{{if gt .unresolved_count 10}}…{{else}}…{{end}}`.

## Project prompt trust

Project-level prompts are treated like untrusted `AGENTS.md` until you confirm them.

1. Everything else works normally - browse, comment and reply.
2. **Finish / Approve is blocked** until you choose:
   - **Trust until they change** (recommended) - re-prompt if `.hunkyard.config.json` or referenced files change
   - **Always trust this project** - use project prompts on future changes without re-prompting
   - **Use Hunkyard defaults** - ignore project prompts for this repo
3. The trust dialog shows **rendered previews** for each configured hook and lists source files.

Trust is stored in global config under `trusted_project_prompts` (keyed by repo root hash).

## Limitations

- Prompt text is not executed as shell, but a malicious project template could still social-engineer an agent. Trust project prompts deliberately.
- Prompt text cannot reliably switch harness permission modes. For Claude Code
  plan-hook approvals, use the global `plan_approve_mode` setting for a
  deterministic session-only switch; the approve hook decision does not forward
  `on_finish_approved` text to Claude Code. Other harnesses still require their
  own permission controls.

## See also

- [Configuration](guide.md#configuration) - `hunkyard config --generate`, global vs project keys
- [hunkyard skill](../integrations/) - how agents consume finish JSON
