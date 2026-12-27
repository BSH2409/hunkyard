# Hunkyard — Codex CLI Integration

Files that connect the OpenAI Codex CLI to Hunkyard for browser reviews and coding preferences. `hunkyard doctor` installs and checks them from one menu.

## What's included

| Path | Install command | Purpose |
|------|----------------|---------|
| `skills/hunkyard/` | `hunkyard install codex` | `$hunkyard` skill: the interactive review loop and coding preferences |
| `plugin/hunkyard/.codex-plugin/plugin.json` | `hunkyard install codex-plugin` | Local marketplace manifest |
| `plugin/hunkyard/skills/*` | `hunkyard install codex-plugin` | Plugin-packaged copy of the skill |
| `directory/plugin.json` | `make codex-plugin-zip` | OpenAI directory listing manifest |

## Install

**Skills only** (on-demand `$hunkyard` when the target is already a file on disk):

```bash
hunkyard install codex              # project: .agents/skills/
hunkyard install --global codex     # global: ~/.agents/skills/
```

**Local marketplace plugin**:

```bash
hunkyard install codex-plugin              # project: plugins/hunkyard/ + .agents/skills/
hunkyard install --global codex-plugin     # global: ~/.codex/plugins/hunkyard/ + ~/.agents/skills/
```

The plugin install also:

1. Registers Hunkyard in `.agents/plugins/marketplace.json` (project) or `~/.agents/plugins/marketplace.json` (global)
2. Enables `hunkyard@local` in `${CODEX_HOME:-~/.codex}/config.toml`
3. Sets `features.plugins`, `features.hooks`, and `features.plugin_hooks` to `true` in that config

Safe to re-run. Existing files are skipped unless you pass `--force`.

## Plan mode and in-chat plans

Ask Codex to save the proposed plan as a Markdown file and invoke `$hunkyard` with that file. You can also open the file from a terminal with `hunkyard plan path/to/plan.md`.

The separate `hunkyard preferences install-hook --host codex` command installs hooks in `${CODEX_HOME:-$HOME/.codex}/hooks.json` that deliver your rules, check commits and pushes against your guards and run rule checks at the end of a turn. Codex runs them only after you trust them in `/hooks`.

## Usage

Once installed:

- Type `$hunkyard` in Codex chat to review local Git changes, a file, or a commit range.
- Ask to save, find or tidy a coding preference; the same skill covers it.

See [agent feedback delivery](../../docs/agent-feedback.md) for persistent waits, host wake behavior, review scope, and the publication lifecycle.

## OpenAI plugin directory

The Desktop-only directory package includes the `hunkyard` skill. Install the CLI for your platform from [Hunkyard releases](https://github.com/BSH2409/hunkyard/releases) and put it on PATH before using it. See the [privacy policy](../../PRIVACY.md) and [terms](../../docs/codex-plugin-terms.md).

Build the skills-only archive from the tag of the latest release, because the skill has to match the CLI people download:

```bash
git checkout vX.Y.Z
make codex-plugin-zip
```

Upload `dist/hunkyard-codex-plugin.zip` in the [OpenAI plugin portal](https://platform.openai.com/plugins) under the verified BSH2409 developer identity. The organization owner or a member with Apps Management Write can upload and submit. Make sure the policy links resolve on the published branch before submitting.

Check **Metadata & Skills** after upload. Bump `version` in `directory/plugin.json` for each updated package, rebuild the ZIP, and upload it again. Once the checks clear, submit the required attestations and publish after approval. If the portal rejects `requires_local_executor`, contact your OpenAI representative with the submitting organization ID. See the [OpenAI submission guide](https://developers.openai.com/plugins/deploy/submission) and [Desktop-only guide](https://developers.openai.com/plugins/deploy/desktop-only).
