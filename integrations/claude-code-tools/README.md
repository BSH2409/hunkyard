# hunkyard-tools

Hunkyard's tools for Claude Code, in one plugin: the Yard sidebar, the animated
status line with updates, and optional tools such as a copy button, undo and
guards. It is installed with Hunkyard's hooks, and `hunkyard tools` lists the
tools; the [guide](../../docs/guide.md#hunkyard-tools) describes them.

`hooks/tool-hooks.tsx` sends each tool call to `hunkyard _tools-hook`, where the
Go packages behind undo, the guards and tests after edits answer it.

The switches of the optional tools are in `~/.hunkyard/tools.json`
(`internal/tools`). The plugin reads them when a session starts and before
every prompt.

## Working on it

This folder is not a whole plugin. `ClaudeTools` in `integrations/embed.go`
adds the Yard from `../claude-code-yard` under `yard/` and gives it this
plugin's name, because Claude Code lets a plugin write only its own state.
`go test ./integrations` builds that plugin and runs `claude plugin validate`
and both sets of plugin tests on it when `claude` is on PATH.
