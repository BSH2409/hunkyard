# Hunkyard — Codex CLI Integration

Drop-in configuration files that teach the OpenAI Codex CLI to use Hunkyard for reviewing plans and code changes.

## What's included

| Path | Install command | Purpose |
|------|----------------|---------|
| `skills/hunkyard/SKILL.md` | `hunkyard install codex` | `$hunkyard` skill — launches the interactive review loop |
| `skills/hunkyard-cli/SKILL.md` | `hunkyard install codex` | CLI reference for local comments and published feedback |
| `plugin/hunkyard/.codex-plugin/plugin.json` | `hunkyard install codex-plugin` | Local marketplace manifest |
| `plugin/hunkyard/skills/*` | `hunkyard install codex-plugin` | Plugin-packaged copies of the skills |
| `directory/plugin.json` | `make codex-plugin-zip` | OpenAI directory listing manifest |

## Install

**Skills only** (on-demand `$hunkyard` when the target is already a file on disk):

```bash
hunkyard install codex              # project: .agents/skills/
cd ~ && hunkyard install codex      # global: ~/.agents/skills/
```

**Local marketplace plugin**:

```bash
hunkyard install codex-plugin              # project: plugins/hunkyard/ + .agents/skills/
cd ~ && hunkyard install codex-plugin      # global: ~/.codex/plugins/hunkyard/ + ~/.agents/skills/
```

The plugin install also:

1. Registers Hunkyard in `.agents/plugins/marketplace.json` (project) or `~/.agents/plugins/marketplace.json` (global)
2. Enables `hunkyard@local` in `~/.codex/config.toml`
3. Sets `features.plugins`, `features.hooks`, and `features.plugin_hooks` to `true` in that config

Safe to re-run. Existing files are skipped unless you pass `--force`.

## Plan mode and in-chat plans

Ask Codex to save the proposed plan as a Markdown file and invoke `$hunkyard` with that file. You can also open the file from a terminal with `hunkyard plan path/to/plan.md`.

The separate `hunkyard preferences install-hook --host codex` command installs preference hooks in `${CODEX_HOME:-$HOME/.codex}/hooks.json`. Run it only when you want those hooks.

## Usage

Once installed:

- Type `$hunkyard` in Codex chat to review local Git changes, a file, or a commit range.
- The `hunkyard-cli` skill covers local comments, replies, and the feedback commands.

See [agent feedback delivery](../../docs/agent-feedback.md) for persistent waits, host wake behavior, review scope, and the publication lifecycle.

## OpenAI plugin directory

The Desktop-only directory package includes four skills. Install the CLI for your platform from [Hunkyard releases](https://github.com/BSH2409/hunkyard/releases) and put it on PATH before using the skills. See the [privacy policy](../../docs/codex-plugin-privacy.md) and [terms](../../docs/codex-plugin-terms.md).

Build the skills-only archive from the repository root:

```bash
make codex-plugin-zip
```

Upload `dist/hunkyard-codex-plugin.zip` in the [OpenAI plugin portal](https://platform.openai.com/plugins) under the verified BSH2409 developer identity. The organization owner or a member with Apps Management Write can upload and submit. Make sure the policy links resolve on the published branch before submitting.

Check **Metadata & Skills** after upload. Bump `version` in `directory/plugin.json` for each updated package, rebuild the ZIP, and upload it again. Once the checks clear, submit the required attestations and publish after approval. If the portal rejects `requires_local_executor`, contact your OpenAI representative with the submitting organization ID. See the [OpenAI submission guide](https://developers.openai.com/plugins/deploy/submission) and [Desktop-only guide](https://developers.openai.com/plugins/deploy/desktop-only).
