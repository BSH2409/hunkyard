// Mirrors internal/yardtui/view.go and hints.go.

import type { Click, Inventory, Region, ViewState, YardProps } from '../types'
import { type Context, ACTIONS, actionsIn, applies, batchActions, itemContexts, labelsOf, offered } from './actions'
import { marksOf } from './marks'
import { KIND_LABELS, SURFACE_MODES, TEXT_MODES, isLive, layerName, packName, repoShortName, statusFilterOf, visibleRules } from './selection'
import { CANCEL_KEY, type Drawn, type Hint, fit, fitHints, flat, keyDisplay, packHints, padRight, widthOf, wrap } from './text'

const HELP_INDENT = 11
const PINNED_HINTS = 2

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
const STOP_HINT = `${CANCEL_KEY} stop`

const SELECT_HINTS: Hint[] = [
  { key: ' ', label: 'mark' },
  { key: 'shift+↑↓ J K', label: 'mark a run' },
  { key: 'shift+pgup pgdn', label: 'mark a page' },
  { key: 'shift+home end', label: 'mark to the first or last' },
  { key: 'esc', label: 'clear marks' },
]

const HELP_SECTIONS: Context[] = ['conflict', 'duplicate', 'observation', 'stale_candidate', 'suggestion', 'rule', 'rules', 'filter', 'pack', 'anywhere']
const HELP_HEADINGS: Partial<Record<Context, string>> = { suggestion: 'Any item', rule: 'Rules', rules: 'Rules tab', filter: 'Filters', pack: 'Packs', anywhere: 'Anywhere' }

const hintsOf = (contexts: Context[], view: ViewState, inventory: Inventory): Hint[] => {
  const marked = marksOf(view).length > 0
  return actionsIn(contexts)
    .filter(action => applies(action, view, inventory) && !(marked && (action.batch || action.single)))
    .map(action => ({ key: action.key, label: labelsOf(action, view, inventory).hint }))
}

export function itemHints(view: ViewState, inventory: Inventory): Hint[] {
  const marked = marksOf(view).length > 0 ? batchActions(view).filter(action => offered(view, inventory, action)) : []
  return [
    ...marked.map(action => ({ key: action.key, label: labelsOf(action, view, inventory).hint })),
    MENU_HINT,
    ...hintsOf(itemContexts(view, inventory), view, inventory),
  ]
}

const batchHints = (): Hint[] =>
  ACTIONS.filter((action, at) => action.batch && ACTIONS.findIndex(other => other.batch && other.key === action.key && other.hint === action.hint) === at).map(action => ({
    key: action.key,
    label: action.hint,
  }))

export function helpLines(width: number): Drawn[] {
  const indent = Math.min(HELP_INDENT, Math.floor(width / 3))
  const section = (heading: string, hints: Hint[]) =>
    packHints(hints, width - indent).map((text, at) => ({ text: (at === 0 ? padRight(' ' + heading, indent) : ' '.repeat(indent)) + text }))
  return [
    ...HELP_SECTIONS.flatMap(on => {
      const hints = actionsIn([on]).map(action => ({ key: action.key, label: action.hint }))
      if (on === 'anywhere') hints.push(MENU_HINT, { key: '←→', label: 'tab' }, { key: CANCEL_KEY, label: 'leave a form' })
      return section(KIND_LABELS[on] ?? HELP_HEADINGS[on]!, hints)
    }),
    ...section('Select', SELECT_HINTS),
    ...section('Marked', batchHints()),
  ]
}

export function escapeButtonOf(view: ViewState): YardProps['escapeButton'] {
  if (view.batch) return 'stop'
  if (view.form) return 'cancel'
  if (view.mode === 'menu' || view.mode === 'help') return 'close'
  return marksOf(view).length > 0 ? 'clear marks' : null
}

export function header(view: ViewState, inventory: Inventory, columns: number): Drawn {
  const tab = (name: string, count: number, isActive: boolean) => (isActive ? `[${name} ${count}]` : ` ${name} ${count} `)
  const suggestions = tab('Suggestions', inventory.suggestions.length, view.tab === 'suggestions')
  const rules = tab('Rules', inventory.rules.filter(isLive).length, view.tab === 'rules')
  const packs = tab('Packs', inventory.packs.length, view.tab === 'packs')
  const labels = `${suggestions} ${rules} ${packs}`
  const title = widthOf(' Yard  ') + widthOf(labels.trimEnd()) > columns ? '' : ' Yard  '
  const tabs = title + labels
  const suggestionsAt = widthOf(title)
  const rulesAt = suggestionsAt + widthOf(suggestions) + 1
  const packsAt = rulesAt + widthOf(rules) + 1
  const isClickable = view.form === null && view.mode !== 'help'
  const clicks = [
    { from: suggestionsAt, to: suggestionsAt + widthOf(suggestions), click: { kind: 'key', key: '1' } as Click },
    { from: rulesAt, to: rulesAt + widthOf(rules), click: { kind: 'key', key: '2' } as Click },
    { from: packsAt, to: packsAt + widthOf(packs), click: { kind: 'key', key: '3' } as Click },
  ]
  const summary = view.tab === 'rules' ? filterSummary(view, inventory, columns - widthOf(tabs) - 4) : { text: '', clicks: [] }
  const gap = columns - widthOf(tabs) - widthOf(summary.text) - 1
  if (summary.text === '' || gap < 3) {
    return isClickable ? { text: tabs.trimEnd(), clicks } : { text: tabs.trimEnd() }
  }
  const at = widthOf(tabs) + gap
  const text = tabs + ' '.repeat(gap) + summary.text + ' '
  return isClickable ? { text, clicks: [...clicks, ...summary.clicks.map(span => ({ ...span, from: span.from + at, to: span.to + at }))] } : { text }
}

/**
 * Mirrors filterSummary in internal/yardtui/view.go; a pane line has one tone,
 * so a filter off its default is not set apart.
 */
function filterSummary(view: ViewState, inventory: Inventory, room: number): Drawn & { clicks: Omit<Region, 'row'>[] } {
  const visible = visibleRules(inventory, view).length
  const total = inventory.rules.filter(rule => isLive(rule) || statusFilterOf(view).matches(rule)).length
  const parts: { text: string; key: string }[] = [
    { text: visible === total ? '' : `${visible} of ${total}`, key: '' },
    { text: `status ${view.statusFilter}`, key: 't' },
    { text: `scope ${view.scopeFilter === '' ? 'all' : repoShortName(view.scopeFilter)}`, key: 'o' },
    { text: `surface ${view.surfaceFilter || 'all'}`, key: 'f' },
    { text: view.search === '' ? '' : `"${view.search}"`, key: '/' },
    { text: view.packFilter === '' ? '' : `pack ${packName(inventory, view.packFilter)}`, key: 'b' },
    { text: view.layerFilter === '' ? '' : `layer ${layerName(view.layerFilter)}`, key: 'L' },
    { text: view.complianceFilter === 'all' ? '' : `compliance ${view.complianceFilter}`, key: 'C' },
    { text: view.byUseful ? 'sort useful' : '', key: 'U' },
  ]
  const isSet = [false, view.statusFilter !== 'live', view.scopeFilter !== '', view.surfaceFilter !== '', view.search !== '', view.packFilter !== '', view.layerFilter !== '', view.complianceFilter !== 'all', view.byUseful]
  const isAtDefault = (part: number) => !isSet[part]
  const dropOrder = [0, 3, 8, 6, 5, 7, 1, 2, 4]
  const joined = () => parts.filter(part => part.text !== '')
  const widthOfJoined = () => widthOf(joined().map(part => part.text).join(FILTER_GAP))
  for (const drop of [...dropOrder.filter(isAtDefault), ...dropOrder.filter(part => !isAtDefault(part))]) {
    if (widthOfJoined() <= room) break
    parts[drop]!.text = ''
  }
  const clicks: Omit<Region, 'row'>[] = []
  let at = 0
  for (const part of joined()) {
    if (part.key !== '') clicks.push({ from: at, to: at + widthOf(part.text), click: { kind: 'key', key: part.key } })
    at += widthOf(part.text) + widthOf(FILTER_GAP)
  }
  return { text: joined().map(part => part.text).join(FILTER_GAP), clicks }
}

const FILTER_GAP = ' · '

export function footer(view: ViewState, inventory: Inventory, columns: number, maxLines: number): Drawn[] {
  if (view.batch) {
    const text = [view.message, STOP_HINT].filter(part => part !== '').join('  ')
    return [{ text: ' ' + (widthOf(text) <= columns - 1 ? text : fit(view.message, columns - 1)) }]
  }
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
    trailing = hintsOf(view.tab === 'rules' ? ['rules', 'anywhere'] : ['anywhere'], view, inventory)
  }
  return [{ text: ' ' + fitHints(leading, trailing, columns - 1, PINNED_HINTS), tone: 'dim' }]
}

