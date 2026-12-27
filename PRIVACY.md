# Privacy policy

This policy covers the Hunkyard command-line program (`hunkyard`) and the Hunkyard plugins and skills for Claude Code and Codex. Hunkyard is open source under the MIT license and is maintained by BSH2409 on GitHub.

## Summary

Hunkyard runs on your computer. The maintainers run no servers that receive your data, and Hunkyard shows no ads. It keeps everything it stores on your machine. Its optional usage log stays local unless you export it and send it yourself.

## What Hunkyard stores on your computer

| Location | Contents | Kept |
| --- | --- | --- |
| `~/.hunkyard/reviews/` | Your review comments, replies and the review state for each repository or set of files | Deleted 14 days after a review was last touched (`stale_review_days`), when you approve with no open comments (`cleanup_on_approve`), or with `hunkyard cleanup` |
| `~/.hunkyard/sessions/` | The port, process ID and directory of each running review | Removed when the review stops |
| `~/.hunkyard/stats.json` | Local usage counts (reviews, rounds, comments) shown by `hunkyard stats` | Until you delete it; turn off with `"disable_stats": true` |
| `~/.hunkyard/telemetry/` | Off unless you turn it on with `"telemetry": true` or `HUNKYARD_TELEMETRY=1`. When on, it records usage events: counts, durations, hashed identifiers and version numbers, never text from you, the agent or the repository. `hunkyard telemetry export` writes them to a file you can choose to share | Compressed after 7 days, deleted after 8 weeks |
| `~/.hunkyard/update-check.json` | The date of the last update check and the latest version seen | Overwritten daily |
| `~/.hunkyard/preferences/` (or `$HUNKYARD_PREFERENCES_HOME/preferences/`) | Preference rules, the feedback they came from with short code excerpts, and maintenance logs | Logs 30 days; rules and evidence until you retire or delete them |

You can delete any of these at any time.

## What leaves your computer

Hunkyard blocks its own outbound connections except in the cases below.

1. **Update check.** Once a day, interactive commands run in a terminal ask GitHub whether a newer release exists. `hunkyard update` downloads it. Both contact only `github.com`, `objects.githubusercontent.com` and `release-assets.githubusercontent.com`, and send what any HTTPS request sends: your IP address and a generic user agent. GitHub's own privacy statement covers those requests. Turn the check off with `"no_update_check": true` in `~/.hunkyard.config.json` or `HUNKYARD_NO_UPDATE_CHECK=1`.
2. **Preference tools you start.** When you run the Preference Yard's auto resolve or Polish actions, or configure automatic preference maintenance, Hunkyard passes a batch of preference observations to the `claude` or `codex` command-line program installed on your computer. The batch can include short code excerpts from the reviews where you gave the feedback. That program sends the batch to its model provider under your own account and that provider's terms. Hunkyard sends nothing to any provider directly.
3. **Pages you review.** In live and preview modes, the page you review loads its own scripts, fonts and images, as it would in your browser. Set `HUNKYARD_BLOCK_EXTERNAL=1` to keep it to local resources.

Your coding agent (Claude Code or Codex) reads the feedback you publish in a review, as it reads any other file or command output. That agent's own privacy terms cover what it sends to its provider.

## Network exposure

By default, a review's web server listens on every network interface (`0.0.0.0`) on port 5000, and its API has no authentication. Anyone who can reach that port can read and change the review. Use `--host 127.0.0.1`, `HUNKYARD_HOST=127.0.0.1` or `"host": "127.0.0.1"` in `~/.hunkyard.config.json` to listen only on your own machine.

## Children

Hunkyard is a developer tool and is not directed at children under 18.

## Changes

Changes to this policy are made in this file, and its Git history records each one.

## Contact

Open an issue at [github.com/BSH2409/hunkyard/issues](https://github.com/BSH2409/hunkyard/issues). For security reports, follow [SECURITY.md](SECURITY.md).
