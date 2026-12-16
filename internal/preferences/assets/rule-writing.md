# How a preference rule is written

One convention for every rule Hunkyard stores, whoever writes it: the developer, daily maintenance, auto resolve or polish. Write specific, short, verifiable instructions. Use concrete examples for patterns and remove stale or contradictory rules.

## The directive

1. **One imperative sentence, one behaviour.** Start with a verb: `Use`, `Keep`, `Name`, `Run`, `Write`. Two behaviours are two rules. At most 240 characters; most fit in 120.
2. **Action first, condition after it.** `<Verb> … when <situation>` or `<Verb> … in <kind of file or task>`, never `When <situation>, <verb> …`: agents follow a rule that opens with what to do far more often than one that opens with a condition. No condition means it always applies within the rule's scope.
3. **Say what to do.** A prohibition names its replacement: `Use X instead of Y`, not `Don't use Y`. A bare `Do not …` is for the rare case with no replacement.
4. **Specific enough to check.** State an action or outcome a reviewer can check in the diff, the test results or the commands that were run. Name the construct, command, file kind or value. `Write clean code` and `Follow best practices` are not rules.
5. **Plain weight.** No capitals for emphasis, no `always`, `never`, `must`, `important`, `strictly`: an imperative already binds. No hedges (`try to`, `where possible`) unless the exception is the point, and then name the exception: `… unless <case>`.
6. **A reason only when it changes behaviour.** Add `so that …` or `because …` when the rule would otherwise be misapplied or over-applied; leave it out when the rule is plain.
7. **Nothing incidental.** No people, tickets, dates, incidents or secrets, and no story of how the rule came about. Keep a path, file name or glob only when it says where the rule applies or names a tool or file the rule requires. Do not repeat the scope: a rule stored for one repository does not say `In <that repository> …`.
8. **The domain's own words**, used the same way in every rule: one term per thing.

## The example

A rule has an example only when the pattern is easier to show than to say (naming, layout, phrasing, a code shape). When it has one, it is exactly this pair:

- `prefer`: the smallest snippet or phrasing that follows the rule as it is worded now.
- `avoid`: the same thing, with the same meaning, done the one way the rule replaces.

Each side is one line of at most 160 characters, with generic identifiers, no private names, paths or data, and no commentary. The two sides differ only in what the rule is about. A rule whose example would need more than one line of context has none, and so does a rule that is plain without one: an example the agent copies literally into unrelated code does harm.

What the developer originally said is evidence for the rule, kept as it was said. It is not the example and is never rewritten.

## Illustrations

A new wording changes how a rule is said, never what it requires.

| Before | After |
| --- | --- |
| `dont use comments that just explain what the code does!!` | `Comment only decisions the code cannot show.` |
| `In Acme always indent Ruby files with tabs` (stored for that repository) | `Indent Ruby files with tabs.` |
| `ALWAYS use a query object, never raw SQL in controllers!` | `Use a query object instead of raw SQL in controllers.` |
| `When a channel signals completion by closing, make the sender close it.` | `Close a completion channel on the sending side.` |
| `Start predicate methods with has_ when they report possession` | unchanged, with prefer `has_billing_address?`, avoid `billing_address?` |
| `Be careful with production scripts` | unchanged: too vague to act on, and nothing the developer said makes it specific |
