---
name: hunkyard
description: Use when the user asks for Hunkyard browser review of local changes, a commit range, or files in Claude CLI. A generic review request does not start an interactive Hunkyard review.
---

# Hunkyard in Claude CLI

Every step runs the `hunkyard` binary. If `command -v hunkyard` finds nothing, stop and tell the user to install it: `curl -fsSL https://raw.githubusercontent.com/BSH2409/hunkyard/main/install.sh | bash` on Linux or macOS, or a binary from https://github.com/BSH2409/hunkyard/releases/latest on Windows. Never run the installer or download anything yourself.

Read [the shared review protocol](references/review-workflow.md), then use the current Claude session to launch and process the review.

For code-change reviews, preserve Git diff mode when selecting code paths. Follow the shared protocol’s mode check so a source-file review is not presented as a Git diff.

Prefix **every** Hunkyard command with `HUNKYARD_OWNER_ID="claude:${CLAUDE_SESSION_ID}"`. Claude's local skill substitution supplies this session's ID; keep that owner for launch, waits, learning, acknowledgment, and replies. If the placeholder is unavailable, use the actual stable current session ID consistently. Never change owners on reconnect or launch a second Claude process.

Example: `HUNKYARD_OWNER_ID="claude:${CLAUDE_SESSION_ID}" hunkyard --range HEAD~1..HEAD`.

In the skills manifest, set each skill's `source` to `claude` (or its plugin's name), and reply to comments with `--author Claude`.

Use Bash with `run_in_background: true` for the initial review. Relay the actual printed local URL while the user reviews.

**Waiting for feedback: if the review prints `status: pending`, run `hunkyard feedback await --session ID --json` (with the owner prefix) ONCE, with Bash `run_in_background: true` and no `timeout`, then end your turn and wait for its completion notification. Never poll, sleep, loop, re-run it while it runs, or wrap it in a shell loop: every repeated wait costs a model call over your whole context. Never pass `--once` unless the user asked for a single check.** It returns as soon as feedback is published. If it prints `status: pending` (after 9 minutes, or when stopped), run its `next_command` once more the same way.

When installed, the Claude `Stop` hook uses `asyncRewake: true` and exits 2 on publication to wake an idle session. Process the named review with the same await command. Hook delivery is a notification, not acknowledgment; use the shared protocol to learn, reply, acknowledge, and advance the round.

Apply returned selected skills through the existing Claude session's normal trust and permissions, then classify human revisions, reply, and acknowledge as described in the shared protocol. Only explicit approval ends the loop. Hunkyard itself performs no provider requests or console injection.
