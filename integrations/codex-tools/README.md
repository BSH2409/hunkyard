# hunkyard-tools for Codex

The hooks behind Hunkyard tools in Codex: undo, the two guards and tests after
edits. This folder is a Codex marketplace with that one plugin. Switching the
first tool on for Codex writes it to `~/.hunkyard/codex-plugins` and installs
it; the [guide](../../docs/guide.md#hunkyard-tools) describes the tools.

## Changing a file in `hunkyard-tools/`

Codex trusts a plugin's hooks by a hash of every file in the plugin's folder.
Any change there, even to a description or an added version number, stops the
hooks until the user trusts them again. So the plugin has no version, it
registers every event the tools need, and the switches are only in
`~/.hunkyard/tools.json`.

The hooks end in `|| exit 1` because Codex takes exit code 2 as a refusal: it
would block every command, and never let a turn end, when `hunkyard` crashes
or is a release without `_tools-hook`.
