---
name: hunkyard-cli
description: Use when reading local Hunkyard feedback, posting replies, or integrating a plugin with its owner-bound CLI/JSON protocol. Not for invoking an interactive review loop — that's the `hunkyard` skill.
---

# Local Hunkyard CLI

First, check that the Hunkyard CLI is on PATH with `command -v hunkyard` or, in PowerShell, `Get-Command hunkyard -CommandType Application`. If it is missing, tell the user to install the CLI for their platform from [Hunkyard releases](https://github.com/BSH2409/hunkyard/releases), ensure it is on PATH, and stop. Do not install it on their behalf.

Read [the shared review protocol](../hunkyard/references/review-workflow.md) for publication, selected skills, hunkyard-preferences classification, acknowledgment, and next rounds. Use the same stable owner environment as the launch; target the explicit `--session ID`.

- `hunkyard feedback await --session ID --json`
- `hunkyard feedback learn --session ID --batch BATCH --decisions FILE --json`
- `hunkyard feedback ack --session ID --batch BATCH --json`
- `hunkyard comments --session ID --json --all`
- `hunkyard comment --session ID --reply-to COMMENT --author Codex 'What changed'`

`feedback await` keeps waiting until feedback is published. Run it once and wait on that same tool session 5 minutes per call, never in 60-second steps: `write_stdin` with empty `chars` and `yield_time_ms: 300000`, and in an `exec` cell also start the cell with `// @exec: {"yield_time_ms": 300000}`. Never poll in a loop, start a second waiter, or repeat it; if it prints `pending`, run its `next_command` once more the same way. Pass `--once` only when the user asked for a single check; `--timeout` (default 45s) bounds each HTTP request.

Use `--json --file FILE` for bulk/multiline replies. The review-summary pseudo-comment is answered as a review-level comment. Let the human resolve threads. Use these commands for local reviews. Published feedback stays on disk until the launching session reads it.
