---
name: hunkyard
description: Use when the user asks for Hunkyard browser review of local changes, a commit range, or files in Codex. A generic review request does not start an interactive Hunkyard review.
---

# Hunkyard in Codex

First, check that the Hunkyard CLI is on PATH with `command -v hunkyard` or, in PowerShell, `Get-Command hunkyard -CommandType Application`. If it is missing, tell the user to install the CLI for their platform from [Hunkyard releases](https://github.com/BSH2409/hunkyard/releases), ensure it is on PATH, and stop. Do not install it on their behalf.

Use the current Codex session to launch the local browser review and process its published feedback. Read [the shared review protocol](references/review-workflow.md), then follow its persistent wait, skill application, preference classification, reply, and acknowledgment loop.

For code-change reviews, preserve Git diff mode when selecting code paths. Follow the shared protocol’s mode check so a source-file review is not presented as a Git diff.

Codex normally exports `CODEX_THREAD_ID`; Hunkyard derives its owner from that value. If it is absent, set `HUNKYARD_OWNER_ID="codex:<this session's stable ID>"` on every Hunkyard command. Reuse the same owner across waits and tool calls. Never invent a new owner on reconnect or resume another agent session.

Run commands with the native execution tool. The initial review command may return `pending` after 45 seconds. Share the printed local URL while the user reviews.

**Waiting for feedback: on `pending`, run `hunkyard feedback await --session ID --json` ONCE, keeping the same owner environment. When the tool yields a running session, wait on that same session 5 minutes per call, never in 60-second steps: `write_stdin` with empty `chars` and `yield_time_ms: 300000`, and in an `exec` cell also start the cell with `// @exec: {"yield_time_ms": 300000}`. Never start a second waiter, sleep, loop, or wrap it in a shell loop: every repeated wait costs a model call over your whole context. Never pass `--once` unless the user asked for a single check.** It returns as soon as feedback is published. If it prints `status: pending` (after 9 minutes, or when stopped), run its `next_command` once more the same way.

Hunkyard does not call a provider, inject terminal input, or start another Codex process. Apply returned selected skills in this existing session, using its normal trust and permissions. Keep the review open until an explicit approval has been processed and acknowledged.
