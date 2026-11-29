// The Yard pane laid out once, for a 40–60 column dock in one column: the
// tabs, the list, then the selected item's detail and its keys, the actions
// menu or the open form, and a footer. The same pass records where a click
// lands (frameOf), so hit-testing reads the geometry the lines were drawn
// with. Mirrors internal/yardtui/view.go, inbox_view.go, menu.go, hints.go
// and frame.go.

import type { Frame, Inventory, InventoryRule, Line, Suggestion, ViewState } from '../types'
import { type Context, actionsIn, applies, itemContexts, labelsOf, menuItems } from './actions'
import { formLines } from './form-lines'
import {
  KIND_LABELS,
  READ_ONLY_MESSAGE,
  SURFACE_MODES,
  STATUS_FILTERS,
  TEXT_MODES,
  isLive,
  observationById,
  repoShortName,
  ruleById,
  scopeName,
  scopeOf,
  selectedRule,
  selectedSuggestion,
  visibleRules,
} from './selection'
import {
  type Drawn,
  type Hint,
  clickable,
  fit,
  fitHints,
  flat,
  framed,
  hanging,
  keyDisplay,
  labelled,
  packHints,
  packed,
  padRight,
  plain,
  plural,
  prefixed,
  widthOf,
  windowStart,
  wrap,
} from './text'

// An inbox row is "KIND  scope  subject": the kind column fits DUPLICATE and
// STALE 999d; the scope column, shared with the rules list, a repository
// name and its "+N" while leaving the subject a third of a 40-column row.
const KIND_WIDTH = 10
const STATUS_WIDTH = 10
const HELP_INDENT = 11
const MAX_EXAMPLES = 2
const MAX_MESSAGE_LINES = 3
const PINNED_HINTS = 2 // "r reload" and "? help" stay in the footer
// Under the open menu the list keeps this many rows; the menu scrolls.
const MENU_LIST_ROWS = 5

const scopeWidth = (columns: number) => Math.max(9, Math.min(12, Math.floor(columns / 5)))

// The model's esc: Escape never reaches the pane, which maps ctrl+g to it.
const CANCEL_KEY = 'ctrl+g'
const MENU_HINTS: Hint[] = [
  { key: '↑↓', label: 'move' },
  { key: 'enter', label: 'run' },
  { key: CANCEL_KEY, label: 'close' },
]
const CHOOSER_HINTS: Hint[] = [
  { key: '↑↓', label: 'move' },
  { key: 'enter', label: 'choose' },
  { key: CANCEL_KEY, label: 'cancel' },
]
const TEXT_HINTS: Hint[] = [
  { key: 'enter', label: 'confirm' },
  { key: CANCEL_KEY, label: 'cancel' },
]
const SURFACE_HINTS: Hint[] = [{ key: ' ', label: 'toggle' }, ...TEXT_HINTS]
// Short of room the confirmation's footer drops ↑↓ first: the chooser shows its cursor.
const CONFIRM_MOVE: Hint[] = [CHOOSER_HINTS[0]!]
const CONFIRM_HINTS: Hint[] = [CHOOSER_HINTS[1]!, { key: 'y', label: 'yes' }, { key: 'n', label: 'no' }, CHOOSER_HINTS[2]!]
const MENU_HINT: Hint = { key: 'enter', label: 'actions' }

const HELP_SECTIONS: Context[] = ['conflict', 'duplicate', 'observation', 'stale_candidate', 'suggestion', 'rule', 'filter', 'anywhere']
const HELP_HEADINGS: Partial<Record<Context, string>> = { suggestion: 'Any item', rule: 'Rules', filter: 'Filters', anywhere: 'Anywhere' }

// ── Hints ───────────────────────────────────────────────────────────────

const hintsOf = (contexts: Context[], view: ViewState, inventory: Inventory): Hint[] =>
  actionsIn(contexts)
    .filter(action => applies(action, view, inventory))
    .map(action => ({ key: action.key, label: labelsOf(action, view, inventory).hint }))

/** The key table: one section per place actions apply, the menu, tab and form keys with the ones that apply anywhere. */
function helpLines(width: number): Drawn[] {
  const indent = Math.min(HELP_INDENT, Math.floor(width / 3))
  return HELP_SECTIONS.flatMap(on => {
    const hints = actionsIn([on]).map(action => ({ key: action.key, label: action.hint }))
    if (on === 'anywhere') hints.push(MENU_HINT, { key: '←→', label: 'tab' }, { key: CANCEL_KEY, label: 'leave a form' })
    const heading = KIND_LABELS[on] ?? HELP_HEADINGS[on]!
    return packHints(hints, width - indent).map((text, at) => ({ text: (at === 0 ? padRight(' ' + heading, indent) : ' '.repeat(indent)) + text }))
  })
}

// ── Header and footer ───────────────────────────────────────────────────

/** The tabs; each label is a click on its tab while no form is open. */
function header(view: ViewState, inventory: Inventory): Drawn {
  const title = ' Yard  '
  const tab = (name: string, count: number, isActive: boolean) => (isActive ? `[${name} ${count}]` : ` ${name} ${count} `)
  const inbox = tab('Inbox', inventory.suggestions.length, view.tab === 'inbox')
  const rules = tab('Rules', inventory.rules.filter(isLive).length, view.tab === 'rules')
  const text = `${title}${inbox} ${rules}`.trimEnd()
  if (view.form !== null || view.mode === 'help') {
    return { text }
  }
  const inboxAt = widthOf(title)
  const rulesAt = inboxAt + widthOf(inbox) + 1
  return {
    text,
    clicks: [
      { from: inboxAt, to: inboxAt + widthOf(inbox), click: { kind: 'key', key: '1' } },
      { from: rulesAt, to: rulesAt + widthOf(rules), click: { kind: 'key', key: '2' } },
    ],
  }
}

function filterLine(view: ViewState): Drawn {
  const scope = view.scopeFilter === '' ? 'all' : repoShortName(view.scopeFilter)
  const search = view.search === '' ? '' : `  search: "${view.search}"`
  return { text: ` status: ${view.statusFilter}  scope: ${scope}  surface: ${view.surfaceFilter || 'all'}${search}`, tone: 'dim' }
}

function footer(view: ViewState, inventory: Inventory, columns: number, maxLines: number): Drawn[] {
  if (view.message !== '') {
    const lines = wrap(flat(view.message), columns - 1)
    const shown = lines.slice(0, maxLines)
    if (lines.length > maxLines) shown[maxLines - 1] = fit(`${shown[maxLines - 1]} …`, columns - 1)
    return shown.map(text => ({ text: ' ' + text }))
  }
  let leading: Hint[] = []
  let trailing: Hint[]
  if (view.mode === 'help') {
    trailing = [{ key: 'any key or click', label: 'closes help' }]
  } else if (view.mode === 'menu') {
    trailing = MENU_HINTS
  } else if (view.mode === 'confirm') {
    leading = CONFIRM_MOVE
    trailing = CONFIRM_HINTS
  } else if (TEXT_MODES.has(view.mode)) {
    trailing = TEXT_HINTS
  } else if (SURFACE_MODES.has(view.mode)) {
    trailing = SURFACE_HINTS
  } else if (view.form) {
    trailing = CHOOSER_HINTS
  } else {
    leading = view.tab === 'rules' ? hintsOf(['filter'], view, inventory) : []
    trailing = hintsOf(['anywhere'], view, inventory)
  }
  return [{ text: ' ' + fitHints(leading, trailing, columns - 1, PINNED_HINTS), tone: 'dim' }]
}

// ── The list ────────────────────────────────────────────────────────────

type List = { entries: string[]; cursor: number; empty: Drawn[] }

const statusTag = (rule: InventoryRule) => (isLive(rule) ? rule.status : rule.superseded_by ? 'merged' : 'retired')

/** The first scope and the count of the others, cutting the name rather than the count. */
function scopeCell(scopes: string[], width: number): string {
  if (scopes.length <= 1) return fit(scopes.join(''), width)
  const more = ` +${scopes.length - 1}`
  return fit(scopes[0]!, width - widthOf(more)) + more
}

/** "KIND  scope  subject": the subject is the first rule's directive or the observation's excerpt. */
function inboxRow(inventory: Inventory, suggestion: Suggestion, width: number): string {
  let kind = KIND_LABELS[suggestion.kind] ?? suggestion.kind.toUpperCase()
  if (suggestion.kind === 'stale_candidate') kind += ` ${suggestion.age_days ?? 0}d`
  let scopes: string[] = []
  let subject = ''
  if (suggestion.kind === 'observation') {
    const observation = observationById(inventory, suggestion.observation_id ?? '')
    scopes = [observation?.repo_key ? repoShortName(observation.repo_key) : 'global']
    subject = `"${flat(observation?.excerpt ?? '')}"`
  } else {
    for (const id of suggestion.rule_ids) {
      const rule = ruleById(inventory, id)
      subject ||= rule ? flat(rule.directive) : id
      const name = rule ? scopeName(scopeOf(rule)) : ''
      if (name !== '' && !scopes.includes(name)) scopes.push(name)
    }
  }
  return kind + ' '.repeat(Math.max(1, KIND_WIDTH + 1 - widthOf(kind))) + padRight(scopeCell(scopes, width), width) + ' ' + subject
}

/** The filters not at their default, as "scope milo"; the status filter when none is. */
function activeFilters(view: ViewState): string[] {
  const active: string[] = []
  if (view.statusFilter !== STATUS_FILTERS[0]!.name) active.push(`status ${view.statusFilter}`)
  if (view.scopeFilter !== '') active.push(`scope ${repoShortName(view.scopeFilter)}`)
  if (view.surfaceFilter !== '') active.push(`surface ${view.surfaceFilter}`)
  if (view.search !== '') active.push(`search "${view.search}"`)
  return active.length > 0 ? active : [`status ${view.statusFilter}`]
}

function listOf(view: ViewState, inventory: Inventory, columns: number): List {
  const width = scopeWidth(columns)
  if (view.tab === 'inbox') {
    return {
      entries: inventory.suggestions.map(suggestion => inboxRow(inventory, suggestion, width)),
      cursor: view.inboxCursor,
      empty: [{ text: ' Inbox clear.' }, { text: ' 2 browses the rules.', tone: 'dim' }],
    }
  }
  const entries = visibleRules(inventory, view).map(rule => {
    const mark = view.marked.includes(rule.id) ? '*' : ' '
    const scope = padRight(fit(scopeName(scopeOf(rule)), width), width)
    return `${mark} ${padRight(statusTag(rule), STATUS_WIDTH)} ${scope} ${flat(rule.directive)}`
  })
  if (inventory.rules.length === 0) {
    return { entries, cursor: view.ruleCursor, empty: [{ text: ' No rules yet', tone: 'dim' }] }
  }
  const what = plain(wrap(`No rules match ${activeFilters(view).join(', ')};`, columns - 1).map(text => ' ' + text))
  const how = plain(wrap('t, o, f or / change the filters.', columns - 1).map(text => ' ' + text), 'dim')
  return { entries, cursor: view.ruleCursor, empty: [...what, ...how] }
}

/** rows rows of the list; the selected row is marked and in the cursor tone across the column. Without a form open a click on a row selects it. */
function listLines(view: ViewState, list: List, rows: number, columns: number): Drawn[] {
  if (list.entries.length === 0) return list.empty
  const start = windowStart(list.cursor, list.entries.length, rows)
  return list.entries.slice(start, start + rows).map((entry, at) => {
    const index = start + at
    const row: Drawn = index === list.cursor ? { text: padRight('❯ ' + entry, columns), tone: 'cursor' } : { text: padRight('  ' + entry, columns) }
    return view.form === null ? clickable(row, { kind: 'row', index }) : row
  })
}

function separator(columns: number, label: string): Drawn {
  const text = label === '' || widthOf(label) + 3 > columns ? '─'.repeat(columns) : '─'.repeat(columns - widthOf(label) - 3) + ` ${label} ─`
  return { text, tone: 'dim' }
}

// ── The detail ──────────────────────────────────────────────────────────

function ruleDetail(rule: InventoryRule, width: number): Drawn[] {
  const scope = rule.scope_kind === 'repository' ? `repository · ${repoShortName(rule.repo_key ?? '')}` : 'global'
  const load = [...rule.surfaces, ...(rule.is_pinned ? ['always'] : [])]
  const seen = `${plural(rule.observations, 'time')} · ${plural(rule.sessions, 'session')}${rule.explicit > 0 ? ` · ${rule.explicit} explicit` : ''}`
  const status = [rule.status, ...(rule.is_accepted ? ['accepted'] : []), ...(rule.is_editable ? [] : ['imported'])]
  const fields: [string, string][] = [
    ['scope', scope],
    ['load', load.join(', ') || 'none'],
    ['seen', seen],
    ['status', status.join(', ')],
  ]
  if (rule.guard_ids.length > 0) fields.push(['guards', String(rule.guard_ids.length)])
  if (rule.conflicts_with.length > 0) fields.push(['conflicts', String(rule.conflicts_with.length)])
  // What the developer said is evidence for the rule, not its example.
  for (const example of rule.examples.slice(0, MAX_EXAMPLES)) fields.push(['said', flat(example)])
  const example = rule.example ? [...labelled('prefer', rule.example.prefer, width), ...labelled('avoid', rule.example.avoid, width)] : []
  return [...plain(wrap(rule.directive, width)), ...example, { text: '' }, ...fields.flatMap(([label, value]) => labelled(label, value, width))]
}

/** "scope · status · seen 3× in 2 sessions · 1 explicit", in parts. */
function memberMeta(rule: InventoryRule): string[] {
  const parts = [scopeName(scopeOf(rule)), statusTag(rule)]
  if (rule.observations > 0) parts.push(`seen ${rule.observations}× in ${plural(rule.sessions, 'session')}`)
  if (rule.explicit > 0) parts.push(`${rule.explicit} explicit`)
  return parts
}

/**
 * One block per member rule, a blank line between blocks: the marker (the
 * selected member of a conflict, the proposed keep of a duplicate) beside
 * the wrapped directive, then the dim meta line, broken between its parts.
 * A click on a conflict's block selects that member.
 */
function memberBlocks(view: ViewState, inventory: Inventory, suggestion: Suggestion, width: number): Drawn[] {
  return suggestion.rule_ids.flatMap((id, at) => {
    const rule = ruleById(inventory, id)
    const isMarked = suggestion.kind === 'conflict' ? at === view.member : id === suggestion.retain_id
    const meta = rule ? plain(packed(memberMeta(rule), ' · ', width - 4).map(text => '  ' + text), 'dim') : []
    const block = [...hanging(isMarked ? '▸ ' : '  ', rule?.directive ?? id, width), ...meta]
    const shown = suggestion.kind === 'conflict' ? block.map(line => clickable({ ...line, text: padRight(line.text, width) }, { kind: 'member', index: at })) : block
    return at > 0 ? [{ text: '' }, ...shown] : shown
  })
}

function suggestionDetail(view: ViewState, inventory: Inventory, suggestion: Suggestion, width: number): Drawn[] {
  const lines = plain(wrap(suggestion.reason, width))
  if (lines.length > 0) lines.push({ text: '' })
  if (suggestion.kind === 'observation') {
    const excerpt = observationById(inventory, suggestion.observation_id ?? '')?.excerpt ?? ''
    return [...lines, ...plain(wrap(`"${excerpt}"`, width))]
  }
  lines.push(...memberBlocks(view, inventory, suggestion, width))
  if (suggestion.kind === 'duplicate') {
    const proposal = [
      ...(suggestion.retain_id ? ['keep the ▸ rule'] : []),
      ...(suggestion.scope_kind ? [`scope ${scopeName({ kind: suggestion.scope_kind, repoKey: suggestion.repo_key ?? '' })}`] : []),
    ].join(', ')
    if (proposal !== '') lines.push({ text: '' }, ...plain(wrap(`suggested: ${proposal}`, width), 'dim'))
  }
  return lines
}

/** The selected rule's or inbox item's detail. */
function detailLines(view: ViewState, inventory: Inventory, width: number): Drawn[] {
  if (view.tab === 'rules') {
    const rule = selectedRule(inventory, view)
    return rule ? ruleDetail(rule, width) : []
  }
  const suggestion = selectedSuggestion(inventory, view)
  return suggestion ? suggestionDetail(view, inventory, suggestion, width) : []
}

// ── The menu ────────────────────────────────────────────────────────────

/** The label on the left and the shortcut on the right; the selected row is marked and in the cursor tone. */
function menuRow(label: string, shortcut: string, selected: boolean, width: number): Drawn {
  const key = keyDisplay(shortcut)
  const room = Math.max(1, width - 2 - widthOf(key) - 1)
  const text = (selected ? '▸ ' : '  ') + padRight(fit(label, room), room) + ' ' + key
  return selected ? { text, tone: 'cursor' } : { text }
}

/** The item's rows or the read-only note, a rule, then the tab's rows; at is the selected row's line. */
function menuLines(view: ViewState, inventory: Inventory, width: number): { lines: Drawn[]; at: number } {
  const { items, viewStart, readOnly } = menuItems(view, inventory)
  const lines: Drawn[] = []
  let at = 0
  items.forEach((item, index) => {
    if (index === viewStart) {
      if (readOnly) lines.push({ text: READ_ONLY_MESSAGE, tone: 'dim' })
      if (index > 0 || readOnly) lines.push({ text: '─'.repeat(width), tone: 'dim' })
    }
    if (index === view.menuCursor) at = lines.length
    lines.push(clickable(menuRow(item.label, item.shortcut, index === view.menuCursor, width), { kind: 'menu', index }))
  })
  return { lines, at }
}

/** The detail cut short over the menu: the menu gets its rows first, the detail keeps its first line; menu rows that do not fit scroll with the cursor. */
function menuArea(view: ViewState, inventory: Inventory, width: number, rows: number): Drawn[] {
  const { lines: menu, at } = menuLines(view, inventory, width)
  const detail = detailLines(view, inventory, width)
  const area: Drawn[] = []
  if (detail.length > 0 && rows >= 3) {
    area.push(...detail.slice(0, Math.max(1, rows - menu.length - 1)))
    while (area.length > 1 && area.at(-1)!.text === '') area.pop()
    area.push({ text: '' })
  }
  const shown = Math.max(0, rows - area.length)
  const start = windowStart(at, menu.length, shown)
  return [...area, ...menu.slice(start, start + shown)]
}

// ── Screen ──────────────────────────────────────────────────────────────

/** What sits under the list in rows rows: the open form, the menu, or the detail with the item's keys last, kept when the detail is cut. */
function areaLines(view: ViewState, inventory: Inventory, width: number, rows: number): Drawn[] {
  if (view.form) return formLines(view, inventory, view.form, width, rows)
  if (view.mode === 'menu') return menuArea(view, inventory, width, rows)
  const body = detailLines(view, inventory, width)
  if (body.length === 0) return []
  const keys = plain(packHints([MENU_HINT, ...hintsOf(itemContexts(view, inventory), view, inventory)], width)).slice(0, rows)
  return [...body, { text: '' }].slice(0, Math.max(0, rows - keys.length)).concat(keys)
}

/** The list, a separator, and the detail, menu or form, in rest rows. */
function bodyLines(view: ViewState, inventory: Inventory, columns: number, rest: number): Drawn[] {
  const list = listOf(view, inventory, columns)
  const width = Math.max(1, columns - 1)
  const margined = (lines: Drawn[]) => lines.map(line => prefixed(' ', line))
  const areaLength = areaLines(view, inventory, width, Number.MAX_SAFE_INTEGER).length
  if ((view.form || view.mode === 'menu') && rest < 3) {
    // Too short for list and area: the open form or menu keeps the rows.
    return margined(areaLines(view, inventory, width, rest)).slice(0, rest)
  }
  if (areaLength === 0 || rest < 3) {
    return listLines(view, list, rest, columns).slice(0, rest)
  }

  const room = rest - 1
  const listWant = Math.max(1, list.entries.length, list.entries.length === 0 ? list.empty.length : 0)
  let listMin = Math.min(listWant, Math.max(1, Math.ceil(room / 2)))
  if (view.form) listMin = 1
  else if (view.mode === 'menu') listMin = Math.max(1, Math.min(listWant, MENU_LIST_ROWS, room - 1))
  const areaRows = Math.min(areaLength, room - listMin)
  const listRows = room - areaRows

  const lines = listLines(view, list, listRows, columns).slice(0, listRows)
  while (lines.length < listRows) lines.push({ text: '' })
  const position = list.entries.length > listRows ? `${list.cursor + 1}/${list.entries.length}` : ''
  return [...lines, separator(columns, position), ...margined(areaLines(view, inventory, width, areaRows).slice(0, areaRows))]
}

/**
 * The pane as at most rows lines of at most columns characters, and where
 * each can be clicked: header, filters (Rules tab), the list, the selected
 * item's detail, the menu or the open form, and a footer with the message
 * or the keys.
 */
export function frameOf(view: ViewState, inventory: Inventory, columns: number, rows: number): Frame {
  if (rows <= 0 || columns <= 0) return { lines: [], regions: [] }
  const top: Drawn[] = [header(view, inventory)]
  if (rows === 1) return framed(top, columns)

  const bottom = footer(view, inventory, columns, rows >= 8 ? MAX_MESSAGE_LINES : 1)
  if (view.tab === 'rules' && view.mode !== 'help' && rows - top.length - bottom.length >= 3) {
    top.push(filterLine(view))
  }
  const rest = Math.max(0, rows - top.length - bottom.length)
  const body = view.mode === 'help' ? helpLines(columns).slice(0, rest) : bodyLines(view, inventory, columns, rest)
  while (body.length < rest) body.push({ text: '' })
  return framed([...top, ...body, ...bottom], columns)
}

/** The pane's lines; see frameOf. */
export const linesOf = (view: ViewState, inventory: Inventory, columns: number, rows: number): Line[] => frameOf(view, inventory, columns, rows).lines

/** The pane when the inventory could not be read: the title, why, and the reload key. */
export function errorLinesOf(error: string, columns: number, rows: number): Line[] {
  if (rows <= 0 || columns <= 0) return []
  const reason = wrap(flat(error), columns - 1).map(text => ({ text: ' ' + text }))
  const body: Line[] = [{ text: ' Yard' }, { text: '' }, ...reason].slice(0, rows - 1)
  while (body.length < rows - 1) body.push({ text: '' })
  const footer: Line = { text: ' r reload', tone: 'dim' }
  return [...body, footer].map(line => ({ ...line, text: fit(line.text, columns) }))
}
