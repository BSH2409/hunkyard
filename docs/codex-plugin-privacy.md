# Hunkyard Codex plugin privacy policy

BSH2409 publishes the Hunkyard Codex plugin. It uses a separately installed Hunkyard CLI to review local files and Git changes and manage coding preferences. The Codex session that invokes a skill receives the command output it requests, including review feedback you publish. OpenAI handles the Codex session under its own privacy terms.

## Local data and retention

Hunkyard stores review comments, snapshots, and session state under `~/.hunkyard/` by default. Preferences, observations, and related artifacts are stored under `${HUNKYARD_PREFERENCES_HOME:-~/.hunkyard}/preferences/`. Review comments can include author names and any information you type. Hunkyard uses that content to display the review and return feedback you publish. Preference observations can include file paths, line references, review feedback, and code excerpts used to learn and maintain rules.

The review sweep removes untouched reviews after 14 days by default. Change `stale_review_days` in the global Hunkyard configuration to adjust that window. Use `hunkyard cleanup` to remove older reviews on demand. Preference maintenance logs and run artifacts are kept for 30 days. Saved rules remain until you change or remove them. Optional local usage logging is off by default. Hunkyard does not automatically upload those logs.

## Network and model access

The CLI starts an unauthenticated HTTP server for browser reviews. It listens on `0.0.0.0:5000` by default, which can make review content accessible to other devices that can reach the port. Run with `--host 127.0.0.1` to restrict access to this machine.

Optional preference features such as Auto Resolve, Polish, and `maintain --auto` can send a preference batch, including relevant code excerpts when present, through a locally installed Codex or Claude CLI. You can choose the adviser in Hunkyard's global configuration. The model provider's privacy and retention terms apply to that request. Automatic maintenance also sends samples of edited code with the pack rules that apply to them. If you invite Claude or Codex to a review's chat, your messages, the recent conversation and up to 64 KB of the reviewed files go to that CLI. Installing a pack or kit from a Git URL runs `git clone` on that address. These features can be left unused, and automatic maintenance can run in local proposal mode without a configured model host.

Release builds check GitHub for a newer release when eligible. Set `"no_update_check": true` in the global Hunkyard configuration to disable the check.

## Configuration and contact

The directory plugin includes skills. Installing the directory plugin does not install the CLI or set up Hunkyard hooks. On explicit request, `hunkyard install codex-plugin` registers the local plugin and updates flags in `${CODEX_HOME:-~/.codex}/config.toml`. The separate `hunkyard preferences install-hook --host codex` command writes hook settings to `${CODEX_HOME:-~/.codex}/hooks.json`.

Contact BSH2409 through [Hunkyard support](https://github.com/BSH2409/hunkyard/issues). Please keep sensitive review content out of public issues. Use [private vulnerability reporting](https://github.com/BSH2409/hunkyard/security/advisories/new) for security reports.
