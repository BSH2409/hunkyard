# hunkyard-yard

hunkyard's Preference Yard in a Claude Code pane, as a mod. The pane lists
the inbox of preference suggestions (conflicts, duplicates, pending
observations, stale candidates) and every learned rule. You accept, pin,
merge, rescope, edit or retire rules with single keys.

**Early version.**

## Install

Needs Claude Code 2.1.287 or later (mods) and the `hunkyard` CLI on your PATH,
with the `hunkyard preferences list` command.

```
/plugin marketplace add BSH2409/hunkyard
/plugin install hunkyard-yard@hunkyard
```

It sits next to the main `hunkyard` plugin from the same marketplace; you can
have both. If `hunkyard` is not on your PATH, set the plugin's `hunkyardBin`
option to its path. To try it from a checkout instead:

```sh
claude --plugin-dir integrations/claude-code-yard
```

## Use

- `/yard` opens the pane, or focuses it when it is open, and reads the rules
- `/yard close` closes it (so does the pane's own close control)

The pane is one `Client` region. Click it once to give it the keys; Escape
gives them back to the prompt. Because Escape never reaches the pane, ctrl+g
leaves a form and closes the actions menu or help, and so does the button
under them (`cancel` under a form, `close` under the menu and help). The
pane reloads the rules after each change and at the end of each of Claude's
turns while it is open.

The pane opens on the Inbox. Each row says what the item is: its kind
(`STALE` with its age), the scope it touches (the first, and `+1` for each
other), and the first rule's directive or the observation's words. The
detail shows each rule of a conflict or duplicate as a block with a dim line
of its scope, status and how often it was seen. The Rules tab groups the
rules by scope, global first and then each repository by name, each group
under a dim header with its rule count (`── milo · 3 ───`); with the scope
filter on one scope there is no header. The cursor, the page keys, the wheel
and clicks pass over the headers, and the position on the separator counts
rules only. The tab's header line shows the filters at its right, as
`status live · scope all · surface all`, with the search and, when the
filters narrow the list, `N of M`; a narrow pane drops whole parts (the
count, then surface, status, scope and the search) rather than cut one, and
a click on a filter steps it as its key does. A rule's
detail shows its example, when it has one, as a `prefer` row and an `avoid`
row under the directive, and what you originally said under `said`: that is
evidence for the rule, not its example.

`enter` opens the actions menu under the selected item's detail: one row per
action the item takes now, with its key at the right, then a rule and the
tab's own rows (on the Rules tab New rule, Polish and the filters; Reload,
Help). ↑ ↓ move, `enter` runs a row as
its key would, ctrl+g closes the menu. A conflict has one `Keep:` row per
rule. A filter row steps through its values and leaves the menu open. The
keys below work with the menu open too.

Keys on the selected inbox item:

| item | key | does |
| --- | --- | --- |
| CONFLICT | `c` | keep the selected rule, retire the others |
| CONFLICT | tab | select the next rule of the conflict |
| DUPLICATE | `m` | merge them (prefilled from the suggestion) |
| DUPLICATE | `d` | keep them separate |
| PENDING | `n` | new rule from the observation |
| PENDING | `i` | ignore the observation |
| STALE | `a` | accept the candidate |
| STALE | `x` | retire it |
| any | `A` | ask Claude |

Keys on the selected rule (Rules tab):

| key | does |
| --- | --- |
| `a` | accept a candidate or dormant rule |
| `g` | rescope: global, or one repository |
| `e` | edit the directive |
| `E` | set the example: prefer, then avoid, each one line of at most 160 characters; on a rule with an example, first change or remove it |
| `s` | choose the surfaces it loads on |
| `p` | pin, or unpin |
| `x` | retire (asks y / n) |
| `u` | restore a rule you retired |
| space | mark it for a merge |
| `m` | merge the marked rules |

On the Rules tab as a whole:

| key | does |
| --- | --- |
| `n` | new rule by hand: the directive (at most 240 characters, counted as you type), the scope (global or a repository; the one the scope filter shows is preselected), the surfaces, then Yes / No |
| `P` | ask Claude to polish the rules of the scope the scope filter shows (every scope when it shows all) |
| `t` `o` `f` `/` | filter by status, scope, surface; search |

Anywhere:

| key | does |
| --- | --- |
| `enter` | open the actions menu |
| `1` `2`, ← → or `h` `l` | Inbox, Rules |
| `j` `k` or ↑ ↓, pageup pagedown, home end | move |
| `r` | reload |
| `?` | help (any key or click closes it) |
| ctrl+g | leave a form, close the menu or help |

In a form, enter confirms. A confirmation is a Yes / No chooser that opens
on No: ↑ ↓ and enter choose, `y` and `n` answer at once. ctrl+g or the
`cancel` button leaves the form.

The pointer does what the keys do. Click a tab to show it, a filter in the
header to step it, a row to select it, and the selected row again to open
the menu; a click on a scope's header does nothing. Click a rule of a conflict
to select it, a menu row to run it, a chooser row to select it (click it
again to choose it), a checklist row to toggle it, and Yes or No to answer.
A click anywhere closes help; a click elsewhere does nothing and never
closes a form. The wheel over the list moves the selection three rows a
notch.

`A` submits a prompt to this session that names the item's rules and asks
Claude for a recommendation. Claude answers in the conversation and does not
change the rules; you apply its answer with the pane's keys.

`P` submits a prompt that asks Claude to polish your own live rules of one
scope with the `hunkyard-preferences-polish` skill (install it with
`hunkyard install --global preferences`, or with the hunkyard plugin). The
skill has Claude read the rules, judge each against one rule-writing
convention, and list the merges, rewordings and example changes it proposes
with the command for each. It changes nothing: you apply what you agree with
from the pane (`e` edits a directive, `E` the example, space and `m` merge).

## Decisions go through the hunkyard CLI

The pane never writes the preference store itself. Each decision runs one
`hunkyard preferences <command> --json` (`accept`, `pin`, `unpin`, `retire`,
`restore`, `rescope`, `edit`, `merge`, `resolve`, `separate`, `ignore`,
`create`; a rule added with `n` is `create` without `--from`), and the pane reads the rules again with
`hunkyard preferences list --json` afterwards. When hunkyard refuses a change
(the rule changed underneath, an imported rule, a full core budget), the
refusal shows as a toast.

- Pins and separations bind daily maintenance: it will not merge away,
  supersede, quarantine or rescope a pinned rule, or merge rules you kept
  separate. Accept, rescope and edit do not bind it; maintenance may still
  act on those rules under its usual evidence rules.
- Imported rules (from a source or team pack) are read-only.
- Claude itself may not run `merge`, `resolve`, `edit`, `rescope`, `unpin` or
  `retire`; the preference hook refuses them. The pane runs them because you
  pressed the key.

## The terminal twin

`hunkyard preferences yard` opens the same Yard full screen in a terminal,
with the same keys, menu and pointer. It quits with `q` and leaves a form
with esc. Its `A` runs the installed claude or codex CLI on the item and can
apply the decision (it shows merges, retires and new rules as proposals
first), and its `*` does that for the whole inbox. This pane's `A` asks this
session instead and changes nothing. Its `P` runs that CLI on the rules of a
scope and walks you through each proposed merge or rewording, applying the
ones you confirm with `y`; this pane's `P` asks this session and changes
nothing.

## Developing

```sh
claude plugin validate integrations/claude-code-yard
claude plugin test integrations/claude-code-yard
```

- `hooks/model.ts` and the modules it gathers are pure: `actions.ts` is the
  one table of actions that the item keys, the footer, help, the menu and
  the key reducer (`keys.ts`, with `forms.ts`) all read; `lines.ts` (with
  `form-lines.ts`) lays the pane out once as its lines and the regions a
  click can land on; `pointer.ts` hit-tests clicks and the wheel against
  those regions; `commands.ts` is the command line each decision runs and
  the prompts `A` and `P` submit.
- `hooks/register.tsx` keeps the inventory and the view in `$.state`, runs
  the commands one at a time in the order the keys arrived, and draws the
  pane as one `<Client module="./client.tsx">`.
- `hooks/client.tsx` draws the lines and holds the keys and clicks the
  hooks module has not acknowledged yet. Each gets the next sequence number,
  and every post carries all of them as
  `{ type: 'keys', keys: [{ seq, key } | { seq, click: { x, y } }, ...] }`:
  a post reaches the hooks module once per frame at most, and a later post
  replaces one not delivered. The hooks module applies only numbers above
  the highest it has seen and hands that number back as the `ackSeq` prop,
  so each runs exactly once, in order. It applies a click at the size it
  last drew the lines at. The wheel reaches the hooks module as the pane's
  `ui.scroll`, with the cell under the pointer.
