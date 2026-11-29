# How a preference rule is written

One convention for every rule Hunkyard stores, whoever writes it: the developer, daily maintenance, auto resolve or polish. It follows what the Claude Code, Cursor and AGENTS.md guidance agree on: specific, short, verifiable instructions are followed more reliably than long or vague ones; concrete examples beat prose for patterns; stale and contradictory rules hurt.

## The directive

1. **One imperative sentence, one behaviour.** Start with a verb: `Use`, `Keep`, `Name`, `Run`, `Write`. Two behaviours are two rules. At most 240 characters; most fit in 120.
2. **Condition first, when there is one.** `When <situation>, <verb> …` or `In <kind of file or task>, <verb> …`. No condition means it always applies within the rule's scope.
3. **Say what to do.** A prohibition names its replacement: `Use X instead of Y`, not `Don't use Y`. A bare `Do not …` is for the rare case with no replacement.
4. **Specific enough to check.** Someone reading a diff can tell whether the rule was followed. Name the construct, command, file kind or value. `Write clean code` and `Follow best practices` are not rules.
5. **Plain weight.** No capitals for emphasis, no `always`, `never`, `must`, `important`, `strictly`: an imperative already binds. No hedges (`try to`, `where possible`) unless the exception is the point, and then name the exception: `… unless <case>`.
6. **A reason only when it changes behaviour.** Add `so that …` or `because …` when the rule would otherwise be misapplied or over-applied; leave it out when the rule is plain.
7. **Nothing incidental.** No people, tickets, dates, incidents, file paths or secrets, and no story of how the rule came about. Do not repeat the scope: a rule stored for one repository does not say `In <that repository> …`.
8. **The domain's own words**, used the same way in every rule: one term per thing.

## The example

A rule has an example only when the pattern is easier to show than to say (naming, layout, phrasing, a code shape). When it has one, it is exactly this pair:

- `prefer`: the smallest snippet or phrasing that follows the rule.
- `avoid`: the same thing done the way the rule replaces.

Each side is one line of at most 160 characters, with generic identifiers, no private names, paths or data, and no commentary. The two sides differ only in what the rule is about. A rule that is plain without an example has none: an example the agent copies literally into unrelated code does harm.

What the developer originally said is evidence for the rule, kept as it was said. It is not the example and is never rewritten.

## Illustrations

| Before | After |
| --- | --- |
| `dont use comments that just explain what the code does!!` | `Comment only decisions the code cannot show.` |
| `In BlogVault always make sure to use tabs` (stored for that repository) | `Indent Ruby files with tabs, including new files.` |
| `Be careful with production scripts` | `Make production scripts read-only unless the task asks for a write.` |
| `Method names for booleans should be good` | `Start boolean method names with can or has.` with prefer `has_malware_scanning?`, avoid `malware_scanning?` |
