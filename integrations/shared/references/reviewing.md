# Reviewing code

How to review a change so that every comment is worth the author's time. Used when somebody asks you to review code, and by Hunkyard's own reviews of pull requests.

## Before you read the code

1. **Learn the intent.** Read the title, the description, the linked issue and the commit messages. Write down in one sentence what should be different afterwards.
2. **Take a first look.** Go through the list of changed files and their sizes. Find the main entry point, the shared code and the risky parts: money, permissions, stored data, migrations, concurrency, public interfaces.
3. **Collect the rules.** Read the repository's own guidance (`AGENTS.md`, `CLAUDE.md`, `CONTRIBUTING.md`, `REVIEW.md`, its review skills), the user's preferences, and the rule packs for the areas you found. Only then start to review.

## Whose rule wins

1. What the user asks for now.
2. What the repository says explicitly.
3. The user's preferences.
4. The standards below.

Where the repository is silent, the standards below apply. Follow the pattern of the surrounding code for anything that is only a matter of style.

When the repository's guidance is wrong for this code, do not follow it silently and do not ignore it silently. Say so in a comment: what the repository suggests, what would be more reasonable here, and why. The author decides.

## What to check, most important first

1. **Purpose.** Does the change do what it says? Report behavior that is missing, and behavior that nobody asked for.
2. **Correctness.** Empty, zero, missing, repeated and very large input. Off-by-one, time zones, rounding, encoding. The error path as well as the success path.
3. **Callers.** Read the unchanged code that calls what changed. Does existing stored data still fit? Do older clients still work?
4. **Security.** Input that reaches a query, a command, a path, a template or a URL. Whether this caller may touch this record, checked on the server. Secrets in code, logs, URLs and error texts. The OWASP Top 10 and the CWE Top 25 are the baseline.
5. **Data.** Migrations that lock or rewrite a large table, that cannot be undone, or that need the new code to run first. Writes that belong in one transaction. Reads that can be slow come before a lock, not inside it.
6. **Concurrency and retries.** What happens when it runs twice, at the same time, or stops in the middle? A timeout does not tell whether the other side did the work, so a retry needs an idempotent operation.
7. **Failure.** Errors are handled where something can be done about them. A replacement error keeps the original as its cause. Nothing returns a value that reads as success after a failure.
8. **Performance.** Queries inside a loop, unbounded results, missing indexes, work repeated on every request. Report it only for sizes that really occur.
9. **Tests.** A test for the changed behavior that fails without the change. It goes through the real code, not a double that hides it.
10. **Design and clean code.** See below.
11. **Documentation.** User-visible changes are described where users look, as current behavior and not as history.

## Clean code

- The direct, plain implementation wins. An abstraction, a wrapper or an option needs a second use that exists today.
- Names say what a value means in the domain and what an operation does. No `data`, `info`, `handle` or `process` where a domain word exists. A name that reads like a question about state must not change state. Units are in the name when they can be confused.
- A helper has a responsibility of its own or a name that explains the domain. A one-line helper with one caller belongs in its caller.
- Code explains itself. A comment gives a reason that the code cannot show, never a narration, a ticket or the history of a fix.
- Each fact is checked once, at the boundary where it enters. Later layers rely on it.
- Shared identifiers live with the domain that owns them. A caller does not reach into another part's internals.
- One value or a list of them is one parameter that takes a list, not two parameters.
- Related results from the same records come from one pass while the loop stays clear.
- A constructor takes what lives as long as the object. Nothing is injected only so that a test can replace it.
- A new use case does not bend a shared mechanism that others rely on in production.
- A user interface reuses the shared components, and shows no helper text that adds nothing.
- No leftovers: dead code, debug output, unused parameters, old names, a fix on top of a fix.
- The whole change reads as one design, and does one thing. An unrelated problem gets its own issue.

## Proving a finding

Before you report something, try to prove yourself wrong:

- Follow the path from a real entry point to the failure, through every caller and guard. A guard on the way ends the finding.
- Name the input or the state, and what the user or the caller then gets.
- Check that the change causes it. A problem that was there before is not this author's.
- Run it when you can. When you cannot, say that it is not reproduced.

Report nothing that a formatter, a linter or the compiler already reports. Report nothing because it "could" be a problem. Ten certain findings that matter beat thirty possible ones, and an empty list is a good result.

## What stops a deployment

| Stops it | Does not stop it |
| --- | --- |
| A bug that people will meet | A suggestion for cleaner code that no rule asks for |
| A security hole | A finding you could not confirm |
| Lost or damaged data | Repository guidance that you disagree with |
| Requested behavior that is missing | A problem that was there before |
| A broken rule of the repository, quoted word for word | A broken preference of the user, which is optional for others |
| | Personal taste, which you leave out entirely |

## Writing a comment

- Put it on the changed line where the author can fix it. Report one cause once, with its other places.
- First what goes wrong and when, then why, then the smallest change that fixes it for every caller.
- Quote the rule when a rule is broken, and say where it stands.
- Say when a comment is optional.
- Write about the code, never about the author. Plain words, no praise, no filler.

Example: "A retry after a timeout sends the receipt twice, because `deliver` runs before the order is marked as sent. Mark it in the same transaction, or give the mail service the order number as its idempotency key."
