// The Yard pane drawn as plain lines in one column, for a 40–60 column
// dock: tabs, the list, then the selected item's detail and its keys, and a
// footer. Mirrors internal/yardtui/view.go and hints.go. Width is counted
// in characters (code points), as the hunkyard-tui mod's model does.

import type { Form, Inventory, InventoryRule, Line, Suggestion, ViewState } from '../types'
import {
  ASK_KEY,
  INBOX_KEYS,
  KIND_LABELS,
  RULE_KEYS,
  RULE_KEY_LABELS,
  SURFACE_MODES,
  TEXT_MODES,
  choiceCount,
  isLive,
  keyDisplay,
  observationById,
  onlyRule,
  repoShortName,
  ruleById,
  ruleKeyRefusal,
  scopeName,
  scopeOf,
  selectedRule,
  selectedSuggestion,
  visibleRules,
} from './selection'

const KIND_WIDTH = 10
const STATUS_WIDTH = 10
const LABEL_WIDTH = 10
const HELP_INDENT = 11
const MAX_EXAMPLES = 2
const MAX_MESSAGE_LINES = 3
const HINT_GAP = '  '
const PINNED_HINTS = 2 // "r reload" and "? help" stay in the footer

type Hint = { key: string; label: string }

const FILTER_HINTS: Hint[] = [
  { key: 't', label: 'status' },
  { key: 'o', label: 'scope' },
  { key: 'f', label: 'surface' },
  { key: '/', label: 'search' },
]
const GLOBAL_HINTS: Hint[] = [
  { key: '1', label: 'inbox' },
  { key: '2', label: 'rules' },
  { key: 'r', label: 'reload' },
  { key: '?', label: 'help' },
]
// The model's esc: Escape never reaches the pane, which maps ctrl+g to it.
const CANCEL_KEY = 'ctrl+g'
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
const CONFIRM_HINTS: Hint[] = [{ key: 'y', label: 'yes' }, { key: 'n', label: 'no' }, TEXT_HINTS[1]!]

const FORM_TITLES: Record<Form['kind'], string> = {
  search: 'Search rules',
  edit: 'Edit directive',
  surfaces: 'Surfaces',
  rescope: 'Rescope',
  retire: 'Retire rule',
  merge: 'Merge rules',
  create: 'New rule',
}

const STEP_PROMPTS: Partial<Record<ViewState['mode'], string>> = {
  mergeRetain: 'keep which rule?',
  rescope: 'which scope?',
  mergeScope: 'which scope?',
  newRuleScope: 'which scope?',
  surfaces: 'load on which surfaces?',
  newRuleSurfaces: 'load on which surfaces?',
}

// ── Text ────────────────────────────────────────────────────────────────

const widthOf = (text: string) => [...text].length

/** Fits text in width characters, ending a shortened text with "…". */
function fit(text: string, width: number): string {
  const chars = [...text]
  if (chars.length <= width) return text
  if (width <= 1) return chars.slice(0, Math.max(0, width)).join('')
  return chars.slice(0, width - 1).join('') + '…'
}

const padRight = (text: string, width: number) => text + ' '.repeat(Math.max(0, width - widthOf(text)))

/** One line: runs of whitespace, line breaks included, become one space. */
const flat = (text: string) => text.replace(/\s+/g, ' ').trim()

/** Breaks text into lines of at most width characters at spaces, and inside words longer than a line. */
function wrap(text: string, width: number): string[] {
  const room = Math.max(1, width)
  const lines: string[] = []
  let current = ''
  for (const word of text.split(/\s+/).filter(Boolean)) {
    if (current !== '' && widthOf(current) + 1 + widthOf(word) <= room) {
      current += ' ' + word
      continue
    }
    if (current !== '') lines.push(current)
    let rest = [...word]
    while (rest.length > room) {
      lines.push(rest.slice(0, room).join(''))
      rest = rest.slice(room)
    }
    current = rest.join('')
  }
  if (current !== '') lines.push(current)
  return lines
}

/** Breaks text at exactly width characters, keeping every space: the editor's lines. */
function hardWrap(text: string, width: number): string[] {
  const chars = [...text]
  const room = Math.max(1, width)
  const lines: string[] = []
  for (let at = 0; at < chars.length; at += room) lines.push(chars.slice(at, at + room).join(''))
  return lines.length > 0 ? lines : ['']
}

const plain = (texts: string[]): Line[] => texts.map(text => ({ text }))

/** Text wrapped beside head, the following lines indented under it. */
function hanging(head: string, text: string, width: number): Line[] {
  const indent = ' '.repeat(widthOf(head))
  return wrap(text, width - widthOf(head)).map((part, at) => ({ text: (at === 0 ? head : indent) + part }))
}

const labelled = (label: string, value: string, width: number) => hanging(padRight(label, LABEL_WIDTH), value, width)

const plural = (count: number, noun: string) => `${count} ${noun}${count === 1 ? '' : 's'}`

/** The first row shown of count rows when rows fit: the cursor sits in the middle unless an end is in view. */
const windowStart = (cursor: number, count: number, rows: number) => Math.max(0, Math.min(cursor - Math.floor(rows / 2), count - rows))

// ── Hints ───────────────────────────────────────────────────────────────

const hintText = (hint: Hint) => `${keyDisplay(hint.key)} ${hint.label}`

/** Joins hints into lines of at most width characters without splitting a key from its label. */
function packHints(hints: Hint[], width: number): string[] {
  const lines: string[] = []
  let current = ''
  for (const hint of hints) {
    const text = hintText(hint)
    if (current !== '' && widthOf(current) + HINT_GAP.length + widthOf(text) > width) {
      lines.push(current)
      current = ''
    }
    current += (current === '' ? '' : HINT_GAP) + text
  }
  if (current !== '') lines.push(current)
  return lines
}

/**
 * Joins leading then trailing hints in width characters. Short of room it
 * drops leading hints from the end, then trailing ones except the last
 * PINNED_HINTS, and marks each run of dropped hints with "…".
 */
function fitHints(leading: Hint[], trailing: Hint[], width: number): string {
  const hints = [...leading, ...trailing]
  const dropOrder: number[] = []
  for (let at = leading.length - 1; at >= 0; at--) dropOrder.push(at)
  for (let at = hints.length - PINNED_HINTS - 1; at >= leading.length; at--) dropOrder.push(at)
  const dropped = hints.map(() => false)
  const joined = () => {
    const parts: string[] = []
    hints.forEach((hint, at) => {
      if (!dropped[at]) parts.push(hintText(hint))
      else if (parts.at(-1) !== '…') parts.push('…')
    })
    return parts.join(HINT_GAP)
  }
  let text = joined()
  for (const at of dropOrder) {
    if (widthOf(text) <= width) break
    dropped[at] = true
    text = joined()
  }
  return text
}

/** The keys the selected item takes, asking the model's own refusal rules. */
function itemHints(view: ViewState, inventory: Inventory): Hint[] {
  if (view.tab === 'rules') {
    const rule = selectedRule(inventory, view)
    if (!rule) return []
    const marked = view.marked.includes(rule.id)
    return RULE_KEYS.filter(key => ruleKeyRefusal(rule, key) === '' && (key !== 'm' || view.marked.length >= 2)).map(key => ({
      key,
      label: key === 'p' && rule.is_pinned ? 'unpin' : key === ' ' && marked ? 'unmark' : RULE_KEY_LABELS[key]!,
    }))
  }
  const suggestion = selectedSuggestion(inventory, view)
  if (!suggestion) return []
  const hints = INBOX_KEYS.filter(hint => {
    if (hint.kind !== suggestion.kind) return false
    if (hint.kind !== 'stale_candidate') return true
    const rule = onlyRule(inventory, suggestion)
    return rule !== undefined && ruleKeyRefusal(rule, hint.key) === ''
  })
  return [...hints, ASK_KEY]
}

/** The key table: one section per inbox kind, asking Claude, then the rule, filter and global keys. */
function helpLines(width: number): Line[] {
  const sections: { heading: string; hints: Hint[] }[] = []
  for (const hint of INBOX_KEYS) {
    const heading = KIND_LABELS[hint.kind]!
    if (sections.at(-1)?.heading !== heading) sections.push({ heading, hints: [] })
    sections.at(-1)!.hints.push(hint)
  }
  sections.push(
    { heading: 'Inbox', hints: [ASK_KEY] },
    { heading: 'Rules', hints: RULE_KEYS.map(key => ({ key, label: RULE_KEY_LABELS[key]! })) },
    { heading: 'Filters', hints: FILTER_HINTS },
    { heading: 'Anywhere', hints: [...GLOBAL_HINTS, { key: CANCEL_KEY, label: 'leave a form' }] },
  )
  const indent = Math.min(HELP_INDENT, Math.floor(width / 3))
  return sections.flatMap(section =>
    packHints(section.hints, width - indent).map((text, at) => ({ text: (at === 0 ? padRight(' ' + section.heading, indent) : ' '.repeat(indent)) + text })),
  )
}

// ── Regions ─────────────────────────────────────────────────────────────

function header(view: ViewState, inventory: Inventory): string {
  const tab = (name: string, count: number, isActive: boolean) => (isActive ? `[${name} ${count}]` : ` ${name} ${count} `)
  const live = inventory.rules.filter(isLive).length
  return ` Yard  ${tab('Inbox', inventory.suggestions.length, view.tab === 'inbox')} ${tab('Rules', live, view.tab === 'rules')}`.trimEnd()
}

function filterLine(view: ViewState): string {
  const scope = view.scopeFilter === '' ? 'all' : repoShortName(view.scopeFilter)
  const search = view.search === '' ? '' : `  search: "${view.search}"`
  return ` status: ${view.statusFilter}  scope: ${scope}  surface: ${view.surfaceFilter || 'all'}${search}`
}

function footer(view: ViewState, columns: number, maxLines: number): Line[] {
  if (view.message !== '') {
    const lines = wrap(flat(view.message), columns - 1)
    const shown = lines.slice(0, maxLines)
    if (lines.length > maxLines) shown[maxLines - 1] = fit(`${shown[maxLines - 1]} …`, columns - 1)
    return shown.map(text => ({ text: ' ' + text }))
  }
  let leading: Hint[] = []
  let trailing: Hint[] = GLOBAL_HINTS
  if (view.mode === 'help') {
    trailing = [{ key: 'any key', label: 'closes help' }]
  } else if (view.mode === 'confirm') {
    trailing = CONFIRM_HINTS
  } else if (TEXT_MODES.has(view.mode)) {
    trailing = TEXT_HINTS
  } else if (SURFACE_MODES.has(view.mode)) {
    trailing = SURFACE_HINTS
  } else if (view.form) {
    trailing = CHOOSER_HINTS
  } else if (view.tab === 'rules') {
    leading = FILTER_HINTS
  }
  return [{ text: ' ' + fitHints(leading, trailing, columns - 1), tone: 'dim' }]
}

function statusTag(rule: InventoryRule): string {
  if (isLive(rule)) return rule.status
  return rule.superseded_by ? 'merged' : 'retired'
}

/** Each list row's text without the cursor column, the cursor, and what an empty list says. */
function listEntries(view: ViewState, inventory: Inventory, columns: number): { entries: string[]; cursor: number; empty: string } {
  if (view.tab === 'inbox') {
    const entries = inventory.suggestions.map(suggestion => padRight(KIND_LABELS[suggestion.kind] ?? suggestion.kind.toUpperCase(), KIND_WIDTH) + ' ' + suggestionSummary(inventory, suggestion))
    return { entries, cursor: view.inboxCursor, empty: 'Nothing to review' }
  }
  const visible = visibleRules(inventory, view)
  const scopeWidth = Math.min(Math.max(0, ...visible.map(rule => widthOf(scopeName(scopeOf(rule))))), columns < 60 ? 8 : 16)
  const entries = visible.map(rule => {
    const mark = view.marked.includes(rule.id) ? '*' : ' '
    const scope = padRight(fit(scopeName(scopeOf(rule)), scopeWidth), scopeWidth)
    return `${mark} ${padRight(statusTag(rule), STATUS_WIDTH)} ${scope} ${flat(rule.directive)}`
  })
  return { entries, cursor: view.ruleCursor, empty: inventory.rules.length === 0 ? 'No rules yet' : 'No rules match the filters' }
}

function suggestionSummary(inventory: Inventory, suggestion: Suggestion): string {
  if (suggestion.kind === 'observation') {
    return `"${flat(observationById(inventory, suggestion.observation_id ?? '')?.excerpt ?? '')}"`
  }
  if (suggestion.kind === 'stale_candidate') {
    const rule = onlyRule(inventory, suggestion)
    return rule ? `${suggestion.age_days ?? 0}d · ${scopeName(scopeOf(rule))}` : ''
  }
  const scopes = suggestion.rule_ids.flatMap(id => {
    const rule = ruleById(inventory, id)
    return rule ? [scopeName(scopeOf(rule))] : []
  })
  return `${plural(suggestion.rule_ids.length, 'rule')} · ${[...new Set(scopes)].sort().join(', ')}`
}

function listLines(entries: string[], cursor: number, empty: string, rows: number): Line[] {
  if (entries.length === 0) return [{ text: ' ' + empty, tone: 'dim' }]
  const start = windowStart(cursor, entries.length, rows)
  return entries.slice(start, start + rows).map((entry, at) => (start + at === cursor ? { text: '❯ ' + entry, tone: 'cursor' } : { text: '  ' + entry }))
}

function ruleDetail(rule: InventoryRule, width: number): Line[] {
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
  for (const example of rule.examples.slice(0, MAX_EXAMPLES)) fields.push(['example', flat(example)])
  return [...plain(wrap(rule.directive, width)), { text: '' }, ...fields.flatMap(([label, value]) => labelled(label, value, width))]
}

function suggestionDetail(view: ViewState, inventory: Inventory, suggestion: Suggestion, width: number): Line[] {
  const lines = plain(wrap(suggestion.reason, width))
  if (lines.length > 0) lines.push({ text: '' })
  if (suggestion.kind === 'observation') {
    const excerpt = observationById(inventory, suggestion.observation_id ?? '')?.excerpt ?? ''
    return [...lines, ...plain(wrap(`"${excerpt}"`, width))]
  }
  suggestion.rule_ids.forEach((id, at) => {
    const marker = suggestion.kind === 'conflict' && at === view.member ? '▸ ' : '  '
    lines.push(...hanging(marker, ruleById(inventory, id)?.directive ?? id, width))
  })
  return lines
}

/** The open form in rows rows; short of rows it drops the title before the widget. */
function formLines(view: ViewState, inventory: Inventory, form: Form, width: number, rows: number): Line[] {
  const prompt = STEP_PROMPTS[view.mode]
  const head: Line[] = [{ text: FORM_TITLES[form.kind] + (prompt ? ` · ${prompt}` : '') }, { text: '' }]
  const bodyLength = formBody(view, inventory, form, width, Number.MAX_SAFE_INTEGER).length
  if (rows - head.length < Math.min(bodyLength, 2)) {
    return formBody(view, inventory, form, width, rows)
  }
  return [...head, ...formBody(view, inventory, form, width, rows - head.length)]
}

function formBody(view: ViewState, inventory: Inventory, form: Form, width: number, rows: number): Line[] {
  if (TEXT_MODES.has(view.mode)) {
    const label = view.mode === 'search' ? 'search' : 'directive'
    return plain(hardWrap(`${label}: ${view.draft}█`, width).slice(-Math.max(1, rows)))
  }
  if (view.mode === 'confirm') {
    const body = [...confirmSummary(inventory, form, width), { text: '' }]
    return [...body.slice(0, Math.max(0, rows - 1)), { text: 'y / n' }]
  }
  return choiceLines(view, inventory, form, rows)
}

function confirmSummary(inventory: Inventory, form: Form, width: number): Line[] {
  if (form.kind === 'retire') {
    return [{ text: 'Retire this rule?' }, ...plain(wrap(ruleById(inventory, form.ruleId)?.directive ?? form.ruleId, width))]
  }
  const scope = labelled('scope', form.scope ? scopeName(form.scope) : '', width)
  if (form.kind === 'merge') {
    return [{ text: `Merge ${form.members.length} rules into this one:` }, ...plain(wrap(form.directive, width)), ...scope]
  }
  return [{ text: 'Create this rule:' }, ...plain(wrap(form.directive, width)), ...scope, ...labelled('load', form.checked.join(', '), width)]
}

function choiceLines(view: ViewState, inventory: Inventory, form: Form, rows: number): Line[] {
  let texts: string[]
  if (view.mode === 'mergeRetain') {
    texts = form.members.map(id => flat(ruleById(inventory, id)?.directive ?? id))
  } else if (SURFACE_MODES.has(view.mode)) {
    texts = form.options.map(option => (form.checked.includes(option) ? '[x] ' : '[ ] ') + option)
  } else {
    texts = form.scopes.map(scopeName)
  }
  const count = choiceCount(view.mode, form)
  const start = windowStart(form.choice, count, rows)
  return texts.slice(start, start + Math.max(1, rows)).map((text, at) => (start + at === form.choice ? { text: '▸ ' + text, tone: 'cursor' } : { text: '  ' + text }))
}

/** The selected item's detail with its keys last; short of rows the keys stay and the detail is cut. */
function itemLines(view: ViewState, inventory: Inventory, width: number): { body: Line[]; keys: Line[] } {
  const keys = plain(packHints(itemHints(view, inventory), width))
  let body: Line[] = []
  if (view.tab === 'rules') {
    const rule = selectedRule(inventory, view)
    if (rule) body = ruleDetail(rule, width)
  } else {
    const suggestion = selectedSuggestion(inventory, view)
    if (suggestion) body = suggestionDetail(view, inventory, suggestion, width)
  }
  if (body.length > 0 && keys.length > 0) body.push({ text: '' })
  return { body, keys }
}

function separator(columns: number, label: string): Line {
  const text = label === '' || widthOf(label) + 3 > columns ? '─'.repeat(columns) : '─'.repeat(columns - widthOf(label) - 3) + ` ${label} ─`
  return { text, tone: 'dim' }
}

// ── Screen ──────────────────────────────────────────────────────────────

/**
 * The pane as at most rows lines of at most columns characters: header,
 * filters (Rules tab), the list, the selected item's detail or the open
 * form, and a footer with the message or the keys.
 */
export function linesOf(view: ViewState, inventory: Inventory, columns: number, rows: number): Line[] {
  if (rows <= 0 || columns <= 0) return []
  const top: Line[] = [{ text: header(view, inventory) }]
  if (rows === 1) return top.map(line => ({ ...line, text: fit(line.text, columns) }))

  const bottom = footer(view, columns, rows >= 8 ? MAX_MESSAGE_LINES : 1)
  if (view.tab === 'rules' && view.mode !== 'help' && rows - top.length - bottom.length >= 3) {
    top.push({ text: filterLine(view), tone: 'dim' })
  }
  const rest = Math.max(0, rows - top.length - bottom.length)
  const body = view.mode === 'help' ? helpLines(columns).slice(0, rest) : bodyLines(view, inventory, columns, rest)
  while (body.length < rest) body.push({ text: '' })
  return [...top, ...body, ...bottom].map(line => ({ ...line, text: fit(line.text, columns) }))
}

/** The pane when the inventory could not be read: the title, why, and the reload key. */
export function errorLinesOf(error: string, columns: number, rows: number): Line[] {
  if (rows <= 0 || columns <= 0) return []
  const reason = wrap(flat(error), columns - 1).map(text => ({ text: ' ' + text }))
  const body: Line[] = [{ text: ' Yard' }, { text: '' }, ...reason].slice(0, rows - 1)
  while (body.length < rows - 1) body.push({ text: '' })
  const footer: Line = { text: ' r reload', tone: 'dim' }
  return [...body, footer].map(line => ({ ...line, text: fit(line.text, columns) }))
}

/** The list, a separator, and the detail or form, in rest rows. */
function bodyLines(view: ViewState, inventory: Inventory, columns: number, rest: number): Line[] {
  const { entries, cursor, empty } = listEntries(view, inventory, columns)
  const width = Math.max(1, columns - 1)
  const form = view.form
  const item = form ? null : itemLines(view, inventory, width)
  const detailLength = form ? formLines(view, inventory, form, width, Number.MAX_SAFE_INTEGER).length : item!.body.length + item!.keys.length
  const margined = (lines: Line[]) => lines.map(line => ({ ...line, text: ' ' + line.text }))
  if (form && rest < 3) {
    // Too short for list and form: the open form keeps the rows.
    return margined(formLines(view, inventory, form, width, rest).slice(0, rest))
  }
  if (detailLength === 0 || rest < 3) {
    return listLines(entries, cursor, empty, rest).slice(0, rest)
  }

  const room = rest - 1
  const listWant = Math.max(1, entries.length)
  const listMin = form ? 1 : Math.min(listWant, Math.max(1, Math.ceil(room / 2)))
  const detailRows = Math.min(detailLength, room - listMin)
  const listRows = room - detailRows

  let detail: Line[]
  if (form) {
    detail = formLines(view, inventory, form, width, detailRows)
  } else {
    const keys = item!.keys.slice(0, detailRows)
    detail = [...item!.body.slice(0, detailRows - keys.length), ...keys]
  }

  const list = listLines(entries, cursor, empty, listRows)
  while (list.length < listRows) list.push({ text: '' })
  const position = entries.length > listRows ? `${cursor + 1}/${entries.length}` : ''
  return [...list, separator(columns, position), ...margined(detail.slice(0, detailRows))]
}
