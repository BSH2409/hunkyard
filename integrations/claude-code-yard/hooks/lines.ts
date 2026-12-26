// The Yard pane laid out once, for a 40–60 column dock in one column: the
// tabs (and the Rules filters), the list, then the selected item's detail and its keys, the actions
// menu or the open form, and a footer. The same pass records where a click
// lands (frameOf), so hit-testing reads the geometry the lines were drawn
// with: a list row is the cursor column, the marker column, then the item.
// Mirrors internal/yardtui/view.go, suggestions_view.go, menu.go and frame.go;
// the header, footer, keys and help are in chrome.ts.

import type { Click, Frame, Inventory, InventoryPack, InventoryRule, Line, RuleGrades, Span, Suggestion, ViewState } from '../types'
import { menuItems } from './actions'
import { footer, header, helpLines, itemHints } from './chrome'
import { formLines } from './form-lines'
import { isMarked, marksOf, rowIds } from './marks'
import {
  COMPLIANCE_GOOD_SHARE,
  type Compliance,
  KIND_LABELS,
  complianceOf,
  NOT_DELIVERED_TEXT,
  READ_ONLY_MESSAGE,
  STATUS_FILTERS,
  isLive,
  layerName,
  observationById,
  packName,
  packTitle,
  prepareRulesFrame,
  repoShortName,
  ruleById,
  sameScope,
  scopeName,
  scopeOf,
  selectedPack,
  selectedRule,
  selectedSuggestion,
  usefulCount,
  visibleRules,
} from './selection'
import {
  type Drawn,
  cellWidth,
  clickable,
  fit,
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

// A suggestion row is "KIND  scope  subject": the kind column fits DUPLICATE and
// STALE 999d; the scope column a repository name and its "+N" while leaving
// the subject a third of a 40-column row. A rules row is "status  directive":
// its scope is the header of the group it is in.
const KIND_WIDTH = 10
const STATUS_WIDTH = 10
const MAX_EXAMPLES = 2
const MAX_MESSAGE_LINES = 3
// A list row starts with the cursor column, then the marker column.
const CURSOR_COLUMN = 2
const MARKER_COLUMN = 2
const MARK_GLYPH = '*'
// Under the open menu the list keeps this many rows; the menu scrolls.
const MENU_LIST_ROWS = 5

const scopeWidth = (columns: number) => Math.max(9, Math.min(12, Math.floor(columns / 5)))

// ── The list ────────────────────────────────────────────────────────────

/**
 * One list row without the cursor and marker columns: an item, or a group
 * header (index -1), which the cursor, the wheel and clicks pass over. A
 * coloured row has spans, and a rule that edits often break a background.
 */
type Entry = { text: string; index: number; spans?: Span[]; background?: string }

/** The rows, the cursor's row, what each item row marks, and what an empty list says. */
type List = { entries: Entry[]; cursor: number; ids: string[]; empty: Drawn[] }

const statusTag = (rule: InventoryRule) => (isLive(rule) ? rule.status : rule.superseded_by ? 'merged' : 'retired')

// Theme keys follow the person's light or dark mode. The theme has a soft
// red background but no soft amber, so a warning's is a fixed colour that
// suits a dark one.
const STATUS_SPANS: Record<string, Omit<Span, 'text'>> = {
  core: { color: 'merged', bold: true },
  active: { color: 'success' },
  candidate: { color: 'warning' },
  dormant: { color: 'warning', dim: true },
  conflicted: { color: 'error' },
  retired: { dim: true },
  merged: { dim: true },
}
const ROW_TINTS: Partial<Record<Compliance, string>> = { warn: '#3a321c', attention: 'diffRemovedDimmed' }
const USEFUL_CELLS = 5
const USEFUL_PER_CELL = 2

/** One cell for every two times grading found the rule useful, so nine or more fill all five. */
function usefulBar(useful: number): Span {
  const filled = Math.min(USEFUL_CELLS, Math.ceil(useful / USEFUL_PER_CELL))
  const text = '▮'.repeat(filled) + '▯'.repeat(USEFUL_CELLS - filled)
  return filled === 0 ? { text, dim: true } : { text, color: 'suggestion' }
}

/** "active     ▮▮▯▯▯ directive", the status in its colour, the bar blue. */
function ruleEntry(rule: InventoryRule, index: number): Entry {
  const status = statusTag(rule)
  const spans: Span[] = [
    { text: status, ...STATUS_SPANS[status] },
    { text: ' '.repeat(Math.max(1, STATUS_WIDTH + 1 - widthOf(status))) },
    usefulBar(usefulCount(rule)),
    { text: ' ' },
    { text: flat(rule.directive), ...(isLive(rule) ? {} : { dim: true }) },
  ]
  const background = ROW_TINTS[complianceOf(rule.graded).band]
  return { text: spans.map(span => span.text).join(''), index, spans, ...(background ? { background } : {}) }
}

/** The first scope and the count of the others, cutting the name rather than the count. */
function scopeCell(scopes: string[], width: number): string {
  if (scopes.length <= 1) return fit(scopes.join(''), width)
  const more = ` +${scopes.length - 1}`
  return fit(scopes[0]!, width - widthOf(more)) + more
}

/** "KIND  scope  subject": the subject is the first rule's directive or the observation's excerpt. */
function suggestionRow(inventory: Inventory, suggestion: Suggestion, width: number): string {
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
function activeFilters(view: ViewState, inventory: Inventory): string[] {
  const active: string[] = []
  if (view.statusFilter !== STATUS_FILTERS[0]!.name) active.push(`status ${view.statusFilter}`)
  if (view.scopeFilter !== '') active.push(`scope ${repoShortName(view.scopeFilter)}`)
  if (view.surfaceFilter !== '') active.push(`surface ${view.surfaceFilter}`)
  if (view.packFilter !== '') active.push(`pack ${packName(inventory, view.packFilter)}`)
  if (view.layerFilter !== '') active.push(`layer ${layerName(view.layerFilter)}`)
  if (view.complianceFilter !== 'all') active.push(`compliance ${view.complianceFilter}`)
  if (view.search !== '') active.push(`search "${view.search}"`)
  return active.length > 0 ? active : [`status ${view.statusFilter}`]
}

/** "── milo · 87 ───" across width characters, for the run of rules of one scope that rules starts with. */
function groupHeader(rules: InventoryRule[], width: number): string {
  const scope = scopeOf(rules[0]!)
  const count = rules.findIndex(rule => !sameScope(scopeOf(rule), scope))
  const label = `── ${scopeName(scope)} · ${count < 0 ? rules.length : count} `
  return label + '─'.repeat(Math.max(0, width - widthOf(label)))
}

const packState = (pack: InventoryPack) => (pack.disabled ? 'off' : 'on')

const packReach = (pack: InventoryPack) => (pack.reach?.length ? pack.reach.join(', ') : 'everywhere')

/** A token count in thousands: plain below 100, to one decimal below 10,000 (5.4k), whole from there (25k). */
export function thousands(count: number): string {
  if (count < 100) return String(count)
  if (count < 9950) {
    const tenths = Math.floor((count + 50) / 100)
    return `${Math.floor(tenths / 10)}.${tenths % 10}k`
  }
  return `${Math.floor((count + 500) / 1000)}k`
}

type PackColumn = { heading: string; cell: (pack: InventoryPack) => string; right: boolean }

/**
 * The pack table's columns after the state. The pane is narrow, so the
 * counts come before the version and reach, which a cut row loses first;
 * muted shows only when a pack has muted rules.
 */
function packColumns(packs: InventoryPack[]): PackColumn[] {
  return [
    { heading: 'pack', cell: packTitle, right: false },
    { heading: 'rules', cell: pack => String(pack.rules), right: true },
    ...(packs.some(pack => pack.muted > 0) ? [{ heading: 'muted', cell: (pack: InventoryPack) => String(pack.muted), right: true }] : []),
    { heading: 'sent', cell: pack => String(pack.delivered), right: true },
    { heading: 'tokens', cell: pack => thousands(pack.tokens), right: true },
    { heading: 'version', cell: pack => (pack.version ? `v${pack.version}` : ''), right: false },
    { heading: 'reach', cell: packReach, right: false },
  ]
}

const PACK_COLUMN_GAP = '  '
const PACK_STATE_WIDTH = 5

/**
 * The pack list as a table: a heading entry, then each pack with its state
 * and its cells padded to each column's widest; a disabled pack's state and
 * name are dim, the other cells always are. Mirrors packTable in
 * internal/yardtui/packs_view.go.
 */
function packTable(packs: InventoryPack[]): { heading: string; entries: Entry[] } {
  const columns = packColumns(packs)
  const cells = packs.map(pack => columns.map(column => column.cell(pack)))
  const widths = columns.map((column, at) => Math.max(cellWidth(column.heading), ...cells.map(row => cellWidth(row[at]!))))
  const aligned = (at: number, text: string) => {
    const gap = ' '.repeat(widths[at]! - cellWidth(text))
    return columns[at]!.right ? gap + text : text + gap
  }
  // The heading starts under the rows' text, past the cursor and marker columns.
  const heading = (' '.repeat(CURSOR_COLUMN + MARKER_COLUMN + PACK_STATE_WIDTH) + columns.map((column, at) => aligned(at, column.heading)).join(PACK_COLUMN_GAP)).trimEnd()
  const entries = packs.map((pack, index): Entry => {
    const dim = pack.disabled ? { dim: true } : {}
    const spans: Span[] = [
      { text: padRight(packState(pack), PACK_STATE_WIDTH), ...dim },
      { text: aligned(0, cells[index]![0]!) + PACK_COLUMN_GAP, ...dim },
      { text: cells[index]!.slice(1).map((cell, at) => aligned(at + 1, cell)).join(PACK_COLUMN_GAP).trimEnd(), dim: true },
    ]
    return { text: spans.map(span => span.text).join(''), index, spans }
  })
  return { heading, entries }
}

/** The suggestions, the rules the filters show, or the installed packs; each scope's rules start with a header naming it. */
function listOf(view: ViewState, inventory: Inventory, columns: number): List {
  if (view.tab === 'packs') {
    const table = packTable(inventory.packs)
    return {
      entries: inventory.packs.length === 0 ? [] : [{ text: table.heading, index: -1 }, ...table.entries],
      cursor: view.packCursor + 1,
      ids: rowIds(view, inventory),
      empty: [{ text: ' No packs installed.' }, ...plain(wrap('Install one with: hunkyard preferences pack install SOURCE', columns - 1).map(text => ' ' + text), 'dim')],
    }
  }
  if (view.tab === 'suggestions') {
    const width = scopeWidth(columns)
    return {
      entries: inventory.suggestions.map((suggestion, index) => ({ text: suggestionRow(inventory, suggestion, width), index })),
      cursor: view.suggestionCursor,
      ids: rowIds(view, inventory),
      empty: [{ text: ' No suggestions.' }, { text: ' 2 browses the rules.', tone: 'dim' }],
    }
  }
  const visible = visibleRules(inventory, view)
  const entries: Entry[] = []
  let cursor = 0
  visible.forEach((rule, index) => {
    if (index === 0 || !sameScope(scopeOf(rule), scopeOf(visible[index - 1]!))) {
      entries.push({ text: groupHeader(visible.slice(index), columns), index: -1 })
    }
    if (index === view.ruleCursor) cursor = entries.length
    entries.push(ruleEntry(rule, index))
  })
  const ids = visible.map(rule => rule.id)
  if (inventory.rules.length === 0) {
    return { entries, cursor, ids, empty: [{ text: ' No rules yet', tone: 'dim' }] }
  }
  const what = plain(wrap(`No rules match ${activeFilters(view, inventory).join(', ')};`, columns - 1).map(text => ' ' + text))
  const how = plain(wrap('t, o, f, b, L or / change the filters.', columns - 1).map(text => ' ' + text), 'dim')
  return { entries, cursor, ids, empty: [...what, ...how] }
}

/**
 * rows rows of the list; the selected row is marked and in the cursor tone
 * across the column, a group header dim, a marked row's marker column
 * starred. When the window would start on a group's first rule it starts
 * on the group's header instead, if the cursor stays in view. Without a
 * form open a click on a row selects it, and one on its marker column
 * marks or unmarks it.
 */
function listLines(view: ViewState, list: List, rows: number, columns: number): Drawn[] {
  if (list.entries.length === 0) return list.empty
  let start = windowStart(list.cursor, list.entries.length, rows)
  if (start > 0 && list.entries[start - 1]!.index < 0 && list.cursor < start - 1 + rows) start -= 1
  const isClickable = view.form === null
  return list.entries.slice(start, start + rows).map((entry, at): Drawn => {
    if (entry.index < 0) {
      const row: Drawn = { text: padRight(entry.text, columns), tone: 'dim' }
      return isClickable ? clickable(row, { kind: 'header' }) : row
    }
    const isSelected = start + at === list.cursor
    const cursor = isSelected ? '❯ ' : '  '
    const marker = isMarked(view, list.ids[entry.index] ?? '') ? `${MARK_GLYPH} ` : '  '
    const text = padRight(cursor + marker + entry.text, columns)
    const row: Drawn = isSelected ? { text, tone: 'cursor' } : { text, ...(entry.background ? { background: entry.background } : {}) }
    if (entry.spans) {
      const padding = ' '.repeat(widthOf(text) - widthOf(cursor + marker + entry.text))
      row.spans = [{ text: cursor + marker }, ...entry.spans, ...(padding === '' ? [] : [{ text: padding }])]
    }
    if (!isClickable) return row
    const select: Click = { kind: 'row', index: entry.index }
    const markerAt = CURSOR_COLUMN
    const itemAt = CURSOR_COLUMN + MARKER_COLUMN
    // The Packs tab marks nothing: its marker column selects the row.
    const mark: Click = view.tab === 'packs' ? select : { kind: 'mark', index: entry.index }
    return {
      ...row,
      clicks: [
        { from: 0, to: markerAt, click: select },
        { from: markerAt, to: itemAt, click: mark },
        { from: itemAt, to: widthOf(text), click: select },
      ],
    }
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
  const status = [rule.status, ...(rule.is_accepted ? ['accepted'] : []), ...(rule.is_editable ? [] : [rule.pack_title || 'imported']), ...(rule.is_muted ? ['muted'] : [])]
  const fields: [string, string, string?][] = [
    ['scope', scope],
    ['load', load.join(', ') || 'none'],
    ['seen', seen],
    ['status', status.join(', ')],
  ]
  if (rule.guard_ids.length > 0) fields.push(['guards', String(rule.guard_ids.length)])
  if (rule.graded) fields.push(...gradingFields(rule.graded))
  if (rule.conflicts_with.length > 0) fields.push(['conflicts', String(rule.conflicts_with.length)])
  if (rule.layer) fields.push(['layer', layerName(rule.layer)])
  if (rule.not_delivered) fields.push(['not sent', NOT_DELIVERED_TEXT[rule.not_delivered] ?? rule.not_delivered])
  // What the developer said is evidence for the rule, not its example.
  for (const example of rule.examples.slice(0, MAX_EXAMPLES)) fields.push(['said', flat(example)])
  const example = rule.example ? [...labelled('prefer', rule.example.prefer, width), ...labelled('avoid', rule.example.avoid, width)] : []
  return [...plain(wrap(rule.directive, width)), ...example, { text: '' }, ...fields.flatMap(([label, value, color]) => coloured(labelled(label, value, width), color))]
}

/** A field's lines with its value, not its label, in color. */
function coloured(lines: Drawn[], color: string | undefined): Drawn[] {
  if (!color) return lines
  return lines.map(line => ({ ...line, spans: [{ text: line.text.slice(0, LABEL_COLUMN) }, { text: line.text.slice(LABEL_COLUMN), color }] }))
}

const LABEL_COLUMN = 10
const COMPLIANCE_COLORS: Partial<Record<Compliance, string>> = { warn: 'warning', attention: 'error' }

/** The grading lines of a rule's detail; mirrors gradingFields in internal/yardtui/health.go. */
function gradingFields(graded: RuleGrades): [string, string, string?][] {
  const fields: [string, string, string?][] = []
  const { share, edits, band } = complianceOf(graded)
  if (share !== null) fields.push(['followed', `${Math.round(share * 100)}% · ${Math.trunc(graded.followed ?? 0)} of ${edits} graded edits`, COMPLIANCE_COLORS[band]])
  else if (edits > 0) fields.push(['followed', `${plural(edits, 'edit')} graded so far, too few to judge`])
  if (graded.ignored > 0) fields.push(['ignored', `${plural(Math.trunc(graded.ignored), 'edit')} broke it while it was in context`])
  const bar = usefulBar(graded.useful)
  fields.push(['useful', `${bar.text} ${plural(Math.round(graded.useful), 'time')}`, bar.color])
  if (Math.round(graded.not_useful) > 0) fields.push(['unhelpful', plural(Math.round(graded.not_useful), 'time')])
  if (share !== null && share < COMPLIANCE_GOOD_SHARE) fields.push(['next', 'Reword it, or deliver it at the edit where it applies'])
  for (const { language, score } of graded.ranks ?? []) fields.push(['base rank', `${language} ${score.toFixed(3)}`])
  return fields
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

function packDetail(pack: InventoryPack, width: number): Drawn[] {
  const fields: [string, string][] = [['pack', pack.name]]
  if (pack.version) fields.push(['version', pack.version])
  if (pack.source) fields.push(['source', pack.source])
  fields.push(['state', packState(pack)], ['rules', `${plural(pack.rules, 'rule')}${pack.muted > 0 ? ` · ${pack.muted} muted` : ''}`], ['reach', packReach(pack)])
  if (pack.displaced > 0) fields.push(['hidden', `${plural(pack.displaced, 'rule')} by personal rules`])
  fields.push(['sent', `${plural(pack.delivered, 'rule')} to sessions in 7 days · ${thousands(pack.tokens)} tokens`])
  return [...plain(wrap(packTitle(pack), width)), { text: '' }, ...fields.flatMap(([label, value]) => labelled(label, value, width))]
}

/** The selected rule's, pack's or suggestion's detail. */
function detailLines(view: ViewState, inventory: Inventory, width: number): Drawn[] {
  if (view.tab === 'rules') {
    const rule = selectedRule(inventory, view)
    return rule ? ruleDetail(rule, width) : []
  }
  if (view.tab === 'packs') {
    const pack = selectedPack(inventory, view)
    return pack ? packDetail(pack, width) : []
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
  // While a batch runs no key but the one that stops it does anything.
  const keys = view.batch ? [] : plain(packHints(itemHints(view, inventory), width)).slice(0, rows)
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
  // The last row is an item, so its index counts the items.
  const position = list.entries.length > listRows ? `${list.entries[list.cursor]!.index + 1}/${list.entries.at(-1)!.index + 1}` : ''
  const marked = marksOf(view).length
  const label = marked > 0 ? [`${marked} marked`, position].filter(part => part !== '').join(' · ') : position
  return [...lines, separator(columns, label), ...margined(areaLines(view, inventory, width, areaRows).slice(0, areaRows))]
}

/**
 * The pane as at most rows lines of at most columns characters, and where
 * each can be clicked: header (with the filters on the Rules tab), the list, the selected
 * item's detail, the menu or the open form, and a footer with the message
 * or the keys.
 */
export function frameOf(viewState: ViewState, inventory: Inventory, columns: number, rows: number): Frame {
  if (rows <= 0 || columns <= 0) return { lines: [], regions: [] }
  const view = prepareRulesFrame(inventory, viewState)
  const top: Drawn[] = [header(view, inventory, columns)]
  if (rows === 1) return framed(top, columns)

  const bottom = footer(view, inventory, columns, rows >= 8 ? MAX_MESSAGE_LINES : 1)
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
