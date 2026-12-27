# Hunkyard preference rules

All commands start with `hunkyard preferences`. Rules live in `${HUNKYARD_PREFERENCES_HOME:-$HOME/.hunkyard}/preferences/`, shared by every supported host. Never edit those files by hand, and never read raw observations or transcripts to learn the rules.

- [Loading rules](#loading-rules)
- [Saving a rule](#saving-a-rule)
- [Finding and changing rules](#finding-and-changing-rules)
- [Guards](#guards)
- [Team packs](#team-packs)
- [Maintenance](#maintenance)

## Loading rules

Hooks load the rules that match the work. Without hooks, or for a different task, run `select --query 'task description' --cwd "$PWD" --json` and read `text`. The user's current instructions and the repository's standards win; repository rules override global ones, and personal rules override packs.

## Saving a rule

1. Separate the edit from the rule. A one-off rename or a factual correction is not a rule. Only the user's own words show what they want; agent text and quotations are context.
2. Save a clear lasting instruction as an explicit rule, and a correction that may apply again as a candidate, which needs more evidence before it applies. Never promote a guess.
3. Write one short imperative that keeps the user's conditions, exceptions and values, as [rule-writing.md](rule-writing.md) describes. Use `global` for a personal habit and `repository` for a local convention.
4. Keep secrets, customer names, pasted code and patches out.

Send the user's words on stdin through a quoted heredoc or a private temporary file, never inside shell code:

- explicit: `capture --explicit --directive 'Prefer names that describe domain behavior.' --scope global --surface naming --json`, or `--scope repository --cwd "$PWD"`
- candidate: `capture --cwd "$PWD" --json`

Surfaces: api, architecture, communication, conduct, database, devops, errors, formatting, frontend, jobs, naming, performance, rails, reviews, ruby, security, services, testing, wordpress.

## Finding and changing rules

Use `search --query TEXT --surface NAME --json` to inspect safe rule summaries, `retire RULE_ID --json` to stop applying a personal rule, `build --json` to regenerate personas, and `audit --duplicates --json` to check integrity. Retiring preserves evidence. When the user wants to browse rules, see why rules were loaded, or check health visually, point them to `hunkyard preferences yard` in a terminal. Do not hand-edit generated files or canonical records.

When the user asks to merge, move, accept, pin or restore rules, read the inventory and its suggestions with `list --json`. You may run `accept RULE_ID`, `pin RULE_ID`, `restore RULE_ID`, `separate RULE_ID RULE_ID...`, `ignore OBSERVATION_ID` and `create --from OBSERVATION_ID --directive T --scope S --surface S... [--prefer T --avoid T]`, and only when the user asked for that change. A rule may carry one example, a `prefer` line and an `avoid` line that agents read under its directive (`example` in `list --json`; `examples` there is what the user said, which is evidence and not the example). Propose one only when the rule's pattern is easier to show than to say, as `edit RULE_ID --prefer T --avoid T`, or `--no-example` to remove one. `merge`, `resolve`, `edit`, `rescope` and `unpin` can stop a rule applying, so the hook refuses them from an agent, as it does `retire`: recommend the exact command and ask the user to run it with `! hunkyard preferences …`, or point them to `hunkyard preferences yard` in a terminal. When the user asks to polish, tidy up or deduplicate their rules as a whole, follow [polish.md](polish.md).

## Guards

Guards enforce some rules when a command runs or a turn ends. When a `git commit` or `git push` is blocked, read the reason, change the action as it says, and if the user still wants it, ask them to run `! hunkyard preferences allow RULE_ID --once` themselves, or the `--session` command the message shows when they want it for the rest of the session. Never run `preferences allow` yourself. When the user asks to enforce a rule, add a guard with `guard add --kind KIND --rule RULE_ID [--pattern P]... --json` (kinds: staged_paths, no_coauthor_trailer, commit_message_format, no_unrequested_commit, diff_check). A `diff_check` guard names one check as its pattern (ruby_single_line_def, ruby_semicolon_statement, js_console_log, todo_without_owner, skipped_test_added); or a check of your own (below); besides blocking at Stop, it posts rule-check comments in Hunkyard reviews, and the reviewer's Confirm or Dismiss is recorded as rule evidence. Add `--match` and `--not-match` examples so a guard proves what it blocks and allows; `guard test --json` re-runs them, and `check --cwd DIR -- COMMAND` reports whether a command would be blocked without side effects. Use `doctor --json` to check hooks and maintenance.

When no built-in check covers the rule, write one:

1. If a single added line shows the breach, use a pattern: `--pattern NAME --file GLOB... --regex RE2 --message TEXT`. If it takes the whole file, write a script and pass `--script FILE` instead of `--regex`. The script starts with `#!`, reads `{"files": [{"path", "content", "added": [line numbers]}]}` on stdin and prints `path:line: message` per breach. If it takes judgement, say so and add no check.
2. Give `--match` and `--not-match` examples as `path:content`, with the good code most likely to be flagged by mistake.
3. Run `guard preview` with these flags and `--cwd REPO --json`, and read the samples. Narrow a check that flags good code.
4. Show the user the definition and the preview. If they agree, save a pattern with `guard add --kind diff_check --rule RULE_ID` and the same flags. The hook refuses a script from an agent: ask the user to run that command with `!`.

## Team packs

Teams share conventions as **team packs**: a folder with `SKILL.md` whose `## References` section links `reference/<surface>.md` files, one `- directive` bullet per rule, plus `pack.json` (name, version, digest). `pack export --name NAME --version V --out DIR --json` writes your global rules as a pack (`--scope repository --cwd DIR` for this repository's rules); `pack import DIR --json` imports someone else's (`--dry-run` first; `--scope repository --cwd DIR` to apply it to one repository); `pack list --json` and `pack remove NAME --json` manage them. A repository can commit its own pack under `.hunkyard/preferences-pack/`; session start imports it for that repository and removes its rules when the folder goes away; `pack remove repo-…` declines it until its content changes. Team-pack rules are removed with their pack, not retired one by one. `export --scope repository --cwd DIR --to FILE` writes this repository's rules as one markdown file. Pack rules rank below personal rules and above source defaults, are never edited by maintenance, and only add directives: a pack cannot change guards, hooks or configuration.

## Maintenance

The session-start summary says when automatic maintenance and auto polish run next (`maintenance due now`, `maintenance in 9h`, `running`); `status --json` has the same under `schedule`. When the user asks to run maintenance or polish now, run `maintain --auto --background --json` (maintenance) or `maintain --auto --polish-now --background --json` (polish): it starts the run in the background and returns `started`, or `disabled` without a configured maintenance host, or `already_running`. Do not wait for the run.

Read [maintenance.md](maintenance.md) to install hooks, consolidate candidates or import legacy lessons.
