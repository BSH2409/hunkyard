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
leaves a form, and so does the `cancel` button under it. The pane reloads
the rules after each change and at the end of each of Claude's turns while
it is open.

The pane opens on the Inbox. Keys on the selected inbox item:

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
| `s` | choose the surfaces it loads on |
| `p` | pin, or unpin |
| `x` | retire (asks y / n) |
| `u` | restore a rule you retired |
| space | mark it for a merge |
| `m` | merge the marked rules |

Filters on the Rules tab: `t` status, `o` scope, `f` surface, `/` search.

Anywhere: `1` Inbox, `2` Rules, `j` `k` or ↑ ↓ move, pageup pagedown,
home end, `r` reload, `?` help (any key closes it). In a form, enter
confirms, `y` / `n` answer a confirmation, and ctrl+g or the `cancel`
button leaves it.

`A` submits a prompt to this session that names the item's rules and asks
Claude for a recommendation. Claude answers in the conversation and does not
change the rules; you apply its answer with the pane's keys.

## Decisions go through the hunkyard CLI

The pane never writes the preference store itself. Each decision runs one
`hunkyard preferences <command> --json` (`accept`, `pin`, `unpin`, `retire`,
`restore`, `rescope`, `edit`, `merge`, `resolve`, `separate`, `ignore`,
`create`), and the pane reads the rules again with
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
with the same keys (it quits with `q`, and has no `A`).

## Developing

```sh
claude plugin validate integrations/claude-code-yard
claude plugin test integrations/claude-code-yard
```

- `hooks/model.ts` (with `selection.ts`, `lines.ts`, `commands.ts`) is pure:
  the key reducer, the command line each decision runs, the prompt `A`
  submits, and the lines the pane draws.
- `hooks/register.tsx` keeps the inventory and the view in `$.state`, runs
  the commands one at a time in the order the keys arrived, and draws the
  pane as one `<Client module="./client.tsx">`.
- `hooks/client.tsx` draws the lines and holds the keys the hooks module has
  not acknowledged yet. Each key gets the next sequence number, and every
  post carries all of them as `{ type: 'keys', keys: [{ seq, key }, ...] }`:
  a post reaches the hooks module once per frame at most, and a later post
  replaces one not delivered. The hooks module applies only numbers above
  the highest it has seen and hands that number back as the `ackSeq` prop,
  so each key runs exactly once.
