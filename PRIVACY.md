# Privacy policy

This policy covers the Hunkyard command-line program (`hunkyard`) and the Hunkyard plugins and skills for Claude Code and Codex. Hunkyard is open source under the MIT license and is maintained by BSH2409 on GitHub.

## Summary

Hunkyard runs on your computer. The maintainers run no servers that receive your data, and Hunkyard shows no ads. Everything it stores stays on your machine unless you use one of the features listed under [What leaves your computer](#what-leaves-your-computer). Its optional usage log stays local unless you export it and send it yourself.

## What Hunkyard stores on your computer

| Location | Contents | Kept |
| --- | --- | --- |
| `~/.hunkyard/reviews/` | Your review comments, replies and chat, published feedback, pasted images and pin screenshots, and snapshots that hold the contents of the reviewed files | Deleted 14 days after a review was last touched (`stale_review_days`), when you approve with no open comments (`cleanup_on_approve`), or with `hunkyard cleanup`. The feedback you published stays, with a note of the folder it was for, until you delete it. An approval the agent has not handled yet keeps its review until it has |
| `~/.hunkyard/sessions/` | The port, process ID and directory of each running review | Removed when the review stops |
| `~/.hunkyard/stats.json` | One record per review: times, file, comment and round counts, branch name, review arguments (which can be file paths) and whether it was approved. Shown by `hunkyard stats` | Until you delete it; turn off with `"disable_stats": true` |
| `~/.hunkyard/telemetry/` | Off unless you turn it on with `"telemetry": true` or `HUNKYARD_TELEMETRY=1`. When on, it records usage events: counts, durations, command and flag names, hashed identifiers, version numbers, and the names of packs from Hunkyard's public pack repository. Never prompts, code, comments, rule text, paths or branch names. `hunkyard telemetry export` writes them to a file you can choose to share | Compressed after 7 days, deleted after 8 weeks |
| `~/.hunkyard/update-check.json` | The date of the last update check and the latest version seen | Overwritten daily |
| `~/.hunkyard/preferences/pack-updates.json` | While the updates tool is on: the date of the last look at your packs' sources, and the packs with new rules | Overwritten daily |
| `~/.hunkyard/tools.json` | Which optional Hunkyard tools are on, the test command you set for each repository, and the address of your chat webhook, which holds its key. Readable only by you | Until you delete it |
| `~/.hunkyard/tools/tests/` | While Tests after edits is on: per session, a hash of the names, sizes and times of the repository's files, and whether a failure was sent back | Removed when the turn ends, or after 7 days |
| `~/.hunkyard/tools/notify-failure` | The title of the last chat message that could not be sent, and why. Readable only by you | Removed once it is reported |
| `~/.hunkyard/review-requests/` | Only after you turn Review requests on: private copies of the repositories it reviews, a record for each pull request with who asked, up to 500 characters of their comment, the findings and the review it posted, a log, and a backup of your crontab. Readable only by you | Copies 14 days after their last use, sooner above 3 GB, and at once when you turn it off. While the tool is on, findings, the posted text and logs go after 30 days, and records 30 days after the pull request closed. When it is off, they stay until you delete them. `hunkyard tools reviews --clear` deletes all of it but the time from which requests count and the backup |
| `~/.hunkyard/handoffs/` | Only after you run `hunkyard handoff` or `/hunkyard handoff`: what you typed in that Claude Code or Codex session, the agent's latest messages, the folder, the branch and the names of changed files. Long messages are shortened. Tool output is left out. Readable only by you. The agent you start with the command reads the file, and its provider receives it | 7 days; the next handoff or review after that deletes it |
| `~/.hunkyard/undo/` | Only while the undo tool is on: copies of the files in each repository where your agent ran a shell command, including untracked files that Git does not ignore, which can hold secrets; the paths each command changed, and when. Never the command's text. Readable only by you | Deleted after 7 days, sooner above 500 MB for a repository, or with `hunkyard undo --clear`. With the tool off, the next `hunkyard`, `hunkyard plan` or `hunkyard undo` deletes what is over 7 days old |
| `~/.hunkyard/tools/denials.json` | A digest of each call the command guard or secret guard blocked, not its text, and whether you allowed it | A day; removed at the next blocked call |
| `~/.hunkyard/preferences/` (or `$HUNKYARD_PREFERENCES_HOME/preferences/`) | Rules, the feedback they came from with short code excerpts, installed packs, guards, activity and session records, backups, and up to 40 samples of code your agent edited, kept to grade pack rules. With rule learning on, also your prompts and the end of each previous agent reply, both cut short; prompts that look like they hold a secret are left out | Rule learning deletes prompts and their verdicts after 30 days, or at once with `hunkyard preferences learning off --forget`. Maintenance removes logs and activity after 30 days and session records after 7. Samples stay until graded or replaced by newer ones. The rest stays until you delete it |
| `~/.hunkyard/plans/` | Stored versions and reviews of plans | Until you delete them |
| `~/.hunkyard/owners/` | A private credential per review, which ties it to the agent session that opened it | Until you delete it |

You can delete any of these at any time.

Your settings are in `~/.hunkyard.config.json`. Setup commands you run also edit Claude Code's `settings.json`, Codex's `hooks.json` and `config.toml` and, for scheduled maintenance, your crontab. Installing the plugin from the Claude Code or Codex plugin directory changes none of these. The review page keeps unsent drafts in your browser's local storage.

## What leaves your computer

Hunkyard blocks its own outbound connections except in the cases below.

1. **Update check.** On release installs, at most once a day, interactive commands run in a terminal and the Hunkyard tools plugin in Claude Code ask GitHub whether a newer release exists. Hunkyard then downloads and installs it, unless `"auto_update": false` or `HUNKYARD_AUTO_UPDATE=0` leaves that to `hunkyard update`. Both contact only `github.com`, `objects.githubusercontent.com` and `release-assets.githubusercontent.com`, and send what any HTTPS request sends: your IP address and a generic user agent. GitHub's own privacy statement covers those requests. Turn the check off with `"no_update_check": true` in `~/.hunkyard.config.json` or `HUNKYARD_NO_UPDATE_CHECK=1`.
2. **Preference tools.** These run the `claude` or `codex` program installed on your computer: the Yard's auto resolve, Polish and check writing, `hunkyard preferences pack grade`, and automatic preference maintenance if you configure it. `hunkyard preferences maintain --proposal FILE` applies a proposal without calling a model. They send it rules and the feedback behind them, which can come from your prompts as well as your reviews and can include short code excerpts. Rule learning, off until you agree to it, sends the prompts and reply endings it keeps, with your rules and those of your packs, twice a day to the program you typed each prompt in. Maintenance and `pack grade` also send the samples of edited code: the file path, up to 4,000 characters of the edit and up to 1,200 characters of code near it.
3. **Agents you invite to a review's chat.** Each message you send them runs that installed program with your message, up to 30 recent review comments, and up to 64 KB of file contents and diffs from the review. Files named like `.env`, credentials or `.pem` are left out, and recognized credential values are redacted. No agent is invited by default.
4. **Packs and kits from a Git URL.** Installing or updating one runs `git clone` on that address with your own Git access.
5. **Messages to your chat.** After you set a webhook with `hunkyard tools notify`, `hunkyard notify` posts to that address: the text your agent wrote, the names of the project and the branch, and, to Google Chat, the session's ID, which keeps its messages in one thread. Recognized credential values are redacted. The chat's provider receives the message, and everyone in that space can read it. `hunkyard tools notify --clear` stops it.
6. **Review requests.** Only after you turn the tool on: your own `gh` asks GitHub every 30 seconds for pull requests that name you, and Git fetches those it reviews. The `codex` or `claude` program gets the changes, the repository's guidance and your matching rules. With `review-requests.post` on, a review that requests changes is posted in your name, which can quote your rules. With `review-requests.web-search` on, the agent also searches the web through its own provider; it is told to keep code and names out of a search. Opening its list of repositories in `hunkyard tools` asks GitHub for the organizations and repositories of your accounts. Your chat gets the pull request's title and address, who asked, and the findings.
7. **Pages you review.** In live and preview modes, the page you review loads its own scripts, fonts and images, as it would in your browser. Set `HUNKYARD_BLOCK_EXTERNAL=1` to keep it to local resources.

The `claude` and `codex` programs send what they are given to their model provider, under your own account and that provider's terms. Hunkyard sends nothing to any provider directly.

Your coding agent (Claude Code or Codex) reads the feedback you publish in a review, as it reads any other file or command output. That agent's own privacy terms cover what it sends to its provider.

## Network exposure

By default, a review's web server listens on every network interface (`0.0.0.0`) on port 5000, and its API has no authentication. Anyone who can reach that port can read and change the review. Use `--host 127.0.0.1`, `HUNKYARD_HOST=127.0.0.1` or `"host": "127.0.0.1"` in `~/.hunkyard.config.json` to listen only on your own machine. When that file exists but cannot be read, for example after a syntax error, a review listens only on your own machine unless `--host` or `HUNKYARD_HOST` says otherwise.

## Children

Hunkyard is a developer tool and is not directed at children under 18.

## Changes

Changes to this policy are made in this file, and its Git history records each one.

## Contact

Open an issue at [github.com/BSH2409/hunkyard/issues](https://github.com/BSH2409/hunkyard/issues). For security reports, follow [SECURITY.md](SECURITY.md).
