# hunkyard-yard

hunkyard's Preference Yard in a Claude Code pane, as a mod. The pane lists
the suggestions to decide (conflicts, duplicates, pending
observations, stale candidates), every learned rule and the installed
packs. You accept, pin, merge, rescope, edit or retire rules, mute pack
rules and turn packs on or off with single keys.

**Early version.**

## Install

Needs Claude Code 2.1.287 or later (mods) and the `hunkyard` CLI on your PATH,
with the `hunkyard preferences list` command.

```
/plugin marketplace add BSH2409/hunkyard
/plugin install hunkyard-yard@hunkyard
```

The `hunkyard-tools` plugin, which comes with Hunkyard's hooks, has the same
`/yard`. Uninstall this one where you have that.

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
does what the terminal's esc does: it leaves a form, closes the actions menu
or help, clears the marks and stops a batch. So does the button under them
(`cancel` under a form, `close` under the menu and help, `clear marks` while
the tab has marks, `stop` while a batch runs). The
pane reloads the rules after each change and at the end of each of Claude's
turns while it is open.

The pane opens on Suggestions. Each row says what the item is: its kind
(`STALE` with its age), the scope it touches (the first, and `+1` for each
other), and the first rule's directive or the observation's words. The
detail shows each rule of a conflict or duplicate as a block with a dim line
of its scope, status and how often it was seen. The Rules tab groups the
rules by scope, global first and then each repository by name, each group
under a dim header with its rule count (`── milo · 3 ───`), also when the
scope filter shows one scope. The cursor, the page keys, the wheel
and clicks pass over the headers, and the position on the separator counts
rules only. The tab's header line shows the filters at its right, as
`status live · scope all · surface all`, with the pack, the layer and the
search when they are set and, when the filters narrow the list, `N of M`; a
narrow pane drops whole parts (the count, then surface, layer, pack, status,
scope and the search) rather than cut one, and a click on a filter steps it
as its key does. A rule's detail shows its example, when it has one, as a
`prefer` row and an `avoid` row under the directive, and what you originally
said under `said`: that is evidence for the rule, not its example. It also
shows the layer the rule ranks in (repository, repository pack, global or
team pack) and, for a pack rule that sessions in this repository do not
receive, why under `not sent`: muted, its pack is turned off, its pack does
not reach this repository, or a personal rule hides it.

Each rule row shows its status in its own colour (core, active, candidate,
dormant, conflicted; retired and merged rules dim) and a five-cell bar for
how often grading found it useful, a cell for every two times. Once at
least 3 graded edits held a rule in context, its detail shows `followed`:
the share of those edits that followed it. Its row turns amber below 80%
and rose below 50%; the figures stay in the detail. `C` filters by
compliance (needs attention, followed, ungraded) and `U` sorts each scope
by usefulness; both wait until some rule has grades. The colours follow
the theme, except the amber, which is a fixed colour for a dark one.

The Packs tab lists the installed packs as a table under a dim heading:
on or off, the pack's emoji and title, its rules, muted rules (only when a
pack has some), how many of its rules sessions received in the last 7 days
and the tokens they cost (in thousands from 100), its version, and where it
applies (`everywhere`, or the directories and remotes it is limited to).
The counts come first, since a narrow pane cuts the end of a row. The
detail adds the source and how many of its rules your own rules hide here.

`enter` opens the actions menu under the selected item's detail: one row per
action the item takes now, with its key at the right, then a rule and the
tab's own rows (on the Rules tab New rule, Polish and the filters; Reload,
Help). ↑ ↓ move, `enter` runs a row as
its key would, ctrl+g closes the menu. A conflict has one `Keep:` row per
rule. A filter row steps through its values and leaves the menu open. The
keys below work with the menu open too.

Keys on the selected suggestion:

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
| any | space | mark it (see below) |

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
| `z` | mute a pack rule, or unmute it (imported rules take no other change) |
| space | mark it (see below) |
| `m` | merge the marked rules |

On the Rules tab as a whole:

| key | does |
| --- | --- |
| `n` | new rule by hand: the directive (at most 240 characters, counted as you type), the scope (global or a repository; the one the scope filter shows is preselected), the surfaces, then Yes / No |
| `P` | ask Claude to polish the rules of the scope the scope filter shows (every scope when it shows all) |
| `t` `o` `f` `b` `L` `/` | filter by status, scope, surface, pack, layer; search (`b` and `L` show when there are pack rules or more than one layer) |
| `C` `U` | filter by compliance; sort each scope by usefulness (once some rule has grades) |

Keys on the selected pack (Packs tab):

| key | does |
| --- | --- |
| `d` | turn the pack off, or back on (packs installed from a source; a repository's own pack is removed instead) |

Anywhere:

| key | does |
| --- | --- |
| `enter` | open the actions menu |
| `1` `2` `3`, ← → or `h` `l` | Suggestions, Rules, Packs |
| `j` `k` or ↑ ↓, pageup pagedown, home end | move |
| shift+↑ ↓ or `J` `K`, shift+pageup pagedown, shift+home end | mark a run of rows |
| `r` | reload |
| `?` | help (any key or click closes it) |
| ctrl+g | leave a form, close the menu or help, clear the marks, stop a batch |

### Marking several items

The Suggestions and Rules tabs mark rows, as the terminal Yard does. space marks or unmarks the
selected row, and a marked row shows `*` in the column left of its kind or
status; the separator under the list counts them (`3 marked`). Holding shift
while you move marks every row you pass: shift+↑ ↓ (or `J` `K`), shift+pageup
pagedown a page at a time, shift+home end to the first or last row. The run
reaches from where you first held shift to the cursor, so moving back over
it unmarks it again; a move without shift ends the run and keeps the marks.
The scope headers of the Rules tab are passed over. ctrl+g, or the
`clear marks` button, clears the marks of the tab you are on. Each tab keeps
its own marks, and a reload keeps those of items that still exist.

While a tab has marks, these keys act on every marked item they fit instead
of the selected row, and skip the others. The keys under the item list them
first, and the actions menu shows them with the count each fits (`Accept 4
marked`), then Clear marks.

| tab | key | acts on the marked |
| --- | --- | --- |
| Suggestions | `a` | stale candidates: accept them |
| Suggestions | `x` | stale candidates: retire them, after one Yes / No for all |
| Suggestions | `i` | pending observations: ignore them |
| Suggestions | `d` | duplicates: keep them separate |
| Suggestions | `A` | every item: ask Claude about all of them in one prompt |
| Rules | `a` | candidate and dormant rules: accept them |
| Rules | `p` | live rules: pin the unpinned ones; when all are pinned, unpin them |
| Rules | `x` | live rules: retire them, after one Yes / No for all |
| Rules | `u` | rules you retired: restore them |
| Rules | `g` | live rules: move them to the one scope you choose |
| Rules | `m` | live rules: merge them |

The items run one after another, each through the command its single key
runs, and the footer shows how far it got (`Retiring 2 of 5…`). Other keys
wait; ctrl+g or `stop` stops after the item running. A refusal does not stop
the rest. The footer then says what happened, as `Accepted 4, skipped 2.` or
`Pinned 2; 1 refused:` and the first refusal, with no toast per item. The
list reloads once, at the end. Handled items lose their marks; skipped and
refused ones stay marked. Keys that need a choice per item (`c`, `m` and `n`
on Suggestions, `e`, `s` and `E` on the Rules tab) say they work on one item
at a time.

In a form, enter confirms. A confirmation is a Yes / No chooser that opens
on No: ↑ ↓ and enter choose, `y` and `n` answer at once. ctrl+g or the
`cancel` button leaves the form.

The pointer does what the keys do. Click a tab to show it, a filter in the
header to step it, a row to select it, and the selected row again to open
the menu; a click on a scope's header does nothing. Click a rule of a conflict
to select it, a menu row to run it, a chooser row to select it (click it
again to choose it), a checklist row to toggle it, and Yes or No to answer.
A click on a row's marker column, the two cells left of its kind or status,
marks or unmarks it.
A click anywhere closes help; a click elsewhere does nothing and never
closes a form. The wheel over the list moves the selection three rows a
notch.

`A` submits a prompt to this session that names the item's rules and asks
Claude for a recommendation; with marks, one prompt asks about every marked
item in turn. Claude answers in the conversation and does not
change the rules; you apply its answer with the pane's keys.

`P` submits a prompt that asks Claude to polish your own live rules of one
scope with the `hunkyard` skill (install it with
`hunkyard install --global claude`, or with the hunkyard plugin). The
skill has Claude read the rules, judge each against one rule-writing
convention, and list the merges, rewordings and example changes it proposes
with the command for each. It changes nothing: you apply what you agree with
from the pane (`e` edits a directive, `E` the example, space and `m` merge).

## When maintenance and polish run next

Outside the pane, the mod says when automatic maintenance and auto polish
run next, from `hunkyard preferences status --json` (its `schedule`), read
at session start, after each of Claude's turns and every five minutes.

- The status line ends with a dim `maint in 9h · polish in 5h`: maintenance
  `due now`, `in 9h` once today's run is done, `running` or `failed`, and
  polish the same with `in 3d` further ahead. A job that is off, or
  maintenance with nothing waiting, is left out. It is added after your own
  status command's output, and left off when that output is hunkyard's own
  `preferences statusline`, which already says it.
- A band above the prompt shows only while there is something to act on:
  observations pending, a failed run, or polish due. It reads
  `preferences  4 observations pending · maint in 9h · polish due now` with
  **maintain now** (`m`) and **polish now** (`p`); the hotkeys work while
  the band has the focus (ctrl+x tab, or a click). A press runs
  `hunkyard preferences maintain --auto --background --json` (with
  `--polish-now` for polish), which starts the run in the background and
  returns at once. The band then shows `maintenance running…` in place of
  the buttons, reads the schedule every ten seconds, and toasts
  `Maintenance finished.` once the run is over. Without
  `preferences_maintenance.host` in `~/.hunkyard.config.json` neither job
  can run, so there is no band; a refusal (`already running`) is a toast.

## Decisions go through the hunkyard CLI

The pane never writes the preference store itself. Each decision runs one
`hunkyard preferences <command> --json` (`accept`, `pin`, `unpin`, `retire`,
`restore`, `rescope`, `edit`, `merge`, `resolve`, `separate`, `ignore`,
`create`; a rule added with `n` is `create` without `--from`; `z` is
`pack mute` or `pack unmute`, `d` is `pack enable` or `pack disable`), and
the pane reads the rules again with `hunkyard preferences list --json`
afterwards. That list judges pack delivery in the directory Claude Code runs
in. When hunkyard refuses a change
(the rule changed underneath, an imported rule, a full core budget), the
refusal shows as a toast.

- Pins and separations bind daily maintenance: it will not merge away,
  supersede, quarantine or rescope a pinned rule, or merge rules you kept
  separate. Accept, rescope and edit do not bind it; maintenance may still
  act on those rules under its usual evidence rules.
- Imported rules (from a team pack) are read-only; `z` mutes or unmutes
  one.
- Claude itself may not run `merge`, `resolve`, `edit`, `rescope`, `unpin` or
  `retire`; the preference hook refuses them. The pane runs them because you
  pressed the key.

## The terminal twin

`hunkyard preferences yard` opens the Yard full screen in a terminal, with
this pane's keys, menu and pointer. The terminal also has a Today tab with
your reviews (`0`, where `hunkyard yard` opens), a Performance tab (`4`),
`W` to write a rule check, `M` to choose the model, `N` and `O` to start
maintenance or polish, and `D` for `hunkyard doctor`. It quits with `q` and leaves a form
with esc. Its `A` runs the installed claude or codex CLI on the item and can
apply the decision (it shows merges, retires and new rules as proposals
first), and its `*` does that for every suggestion. This pane's `A` asks this
session instead and changes nothing. Its `P` runs that CLI on the rules of a
scope and walks you through each proposed merge or rewording, applying the
ones you confirm with `y`; this pane's `P` asks this session and changes
nothing. With marks, its `A` auto resolves the marked items one after
another; this pane's asks this session about all of them at once.

## Developing

```sh
claude plugin validate integrations/claude-code-yard
claude plugin test integrations/claude-code-yard
```

- `hooks/model.ts` and the modules it gathers are pure: `actions.ts` is the
  one table of actions that the item keys, the footer, help, the menu and
  the key reducer (`keys.ts`, with `forms.ts`) all read, including which
  work on marks and what they fit; `marks.ts` keeps each tab's marks and a
  shift run, `batch.ts` what a batch runs and how it tallies; `lines.ts`
  (with `form-lines.ts` and `chrome.ts`) lays the pane out once as its lines
  and the regions a click can land on; `pointer.ts` hit-tests clicks and the wheel against
  those regions; `commands.ts` is the command line each decision runs and
  the prompts `A` and `P` submit.
- `hooks/schedule.ts` is pure too: it reads the `schedule` of
  `status --json` and makes the status line's tail, the band and the
  replies of a run started from it.
- `hooks/register.tsx` keeps the inventory and the view in `$.state`, runs
  the commands one at a time in the order the keys arrived (a batch one
  item per turn, so ctrl+g can stop it between items), and draws the pane
  as one `<Client module="./client.tsx">`.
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
