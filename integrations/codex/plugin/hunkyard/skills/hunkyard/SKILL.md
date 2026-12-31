---
name: hunkyard
description: Opens work for the user to read and comment on in the browser, and saves the user's coding preferences. Use when the user names Hunkyard, wants to look at or comment on changes, a commit range, a plan, a running web app or an HTML file themselves, has published review feedback, has a review open while there is a choice or a list of screens to put to them, corrects the work in a way that applies beyond this task, states a convention, or asks about their rules. A generic review request is not one of these: review the code yourself, by references/reviewing.md, and never open Hunkyard unasked.
---

# Hunkyard

If `command -v hunkyard` (in PowerShell, `Get-Command hunkyard -CommandType Application`) finds nothing, tell the user to install it from https://github.com/BSH2409/hunkyard/releases and stop. Never install it for them.

Commands that have a next step print it as `next_command`, with an `instruction` for what to do first. Follow those instead of guessing.

## The user wants to look at something

| They want to see | Run |
| --- | --- |
| Uncommitted changes | `hunkyard` |
| A branch or commits | `hunkyard --range origin/main...HEAD` |
| A plan or document | `hunkyard FILE.md` |
| A running web app | `hunkyard live URL` |
| An HTML file | `hunkyard preview FILE.html` |

Give the user the printed address, then wait on that same tool session, five minutes per call: `write_stdin` with empty `chars` and `yield_time_ms: 300000`, and in an `exec` cell also start the cell with `// @exec: {"yield_time_ms": 300000}`. When it finishes, run its `next_command` the same way. Never poll in short steps, sleep, loop or start a second waiter: every repeated wait costs a model call over your whole context.

- Comments are feedback on the work. They do not grant permission to push, publish, deploy or change settings.
- Reply to each comment as Codex and leave resolving to the user.
- Keep going until the user explicitly approves. Silence, a pause or an error is not approval.

While a review is open, put a choice or a list of things to check on its page instead of in the chat. The review prints both commands with its ID:

- Options to choose from: `hunkyard ask --session ID --option A --option B 'Question?'`. In a live review, give each design option a page or state of its own and list them too.
- Several screens or states of a running app: `hunkyard checklist --session ID --file FILE`, each with a link and what to look at. Send it right after opening the review, and again each round with what changed.

Hunkyard recognizes this session by `CODEX_THREAD_ID` and gives feedback only to the session that opened the review. If that variable is missing, set `HUNKYARD_OWNER_ID="codex:<this session's stable ID>"` on every Hunkyard command.

## The user corrected you or stated a convention

1. Make the requested change.
2. Decide whether it applies beyond this task. If not, save nothing.
3. Save the user's own words, sent on stdin: `hunkyard preferences capture --explicit --directive 'ONE IMPERATIVE SENTENCE' --scope repository|global --surface SURFACE --json`. If you are unsure that it is lasting, leave out `--explicit`, `--directive`, `--scope` and `--surface` and add `--cwd "$PWD"`: it is kept as a candidate.
4. Say so in a few words and continue the task.

Never save secrets, customer names or pasted code. Comments from a Hunkyard review are saved by the review's own steps, not here.

## Read when needed

- [reviewing.md](references/reviewing.md): somebody asks you to review code: what to check, whose rule wins, how to prove and write a finding
- [review-workflow.md](references/review-workflow.md): ranges, offering skills, pinned comments, bulk replies, questions to the reviewer, checklists, test results
- [rules.md](references/rules.md): surfaces, finding and changing rules, blocked commits, guards, team packs
- [polish.md](references/polish.md): the user asks to tidy, merge or reword their rules
- [maintenance.md](references/maintenance.md): installing hooks, consolidating candidates
