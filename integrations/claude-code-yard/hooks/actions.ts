// Mirrors internal/yardtui/actions.go and menu.go, less what the pane has no
// counterpart for: `Quit`, and `Auto resolve` and `Resolve all`, where the pane
// has `A` to ask Claude (about the marked items, with marks). The terminal's
// `P` runs a polish itself; the pane's asks Claude for one.

import type { Inventory, InventoryRule, Suggestion, ViewState } from '../types'
import {
  type Fits,
  fitsKind,
  fitsRule,
  ignoreBatch,
  pinBatch,
  pinNarrowed,
  ruleBatch,
  separateBatch,
  singleOnly,
  unpinsMarked,
} from './batch'
import {
  CONFIRM_NO,
  GONE_RULE,
  MERGE_NEEDS_TWO,
  type Result,
  blankForm,
  none,
  scopeIndex,
  startCreate,
  startExample,
  startMarkedMerge,
  startMerge,
  startRescopeBatch,
  startRetireBatch,
} from './forms'
import { clearedMarks, cursorOf, isMarked, markedInOrder, marksOf, selectedId, toggledMark } from './marks'
import {
  COMPLIANCE_FILTERS,
  STATUS_FILTERS,
  layerName,
  layersInUse,
  onlyRule,
  packName,
  packsInUse,
  repoShortName,
  ruleById,
  ruleKeyRefusal,
  scopeChoices,
  scopeOf,
  selectedPack,
  selectedRule,
  selectedSuggestion,
  sortedUnique,
} from './selection'
import { flat, keyDisplay } from './text'

export type Context = Suggestion['kind'] | 'suggestion' | 'rule' | 'rules' | 'filter' | 'pack' | 'anywhere' | 'marks'

type Labels = { hint: string; menu: string }

type BatchSpec = {
  fits: Fits
  narrow?: (view: ViewState, inventory: Inventory, ids: string[]) => string[]
  minimum?: number
  begin: (view: ViewState, inventory: Inventory, ids: string[]) => Result
}

export type Action = {
  key: string
  hint: string
  menu: string
  on: Context[]
  cycles?: boolean
  refusal?: (view: ViewState, inventory: Inventory) => string
  labels?: (view: ViewState, inventory: Inventory) => Labels
  run: (view: ViewState, inventory: Inventory) => Result
  batch?: BatchSpec
  single?: boolean
}

function actionRule(view: ViewState, inventory: Inventory): InventoryRule | string {
  if (view.tab === 'rules') {
    return selectedRule(inventory, view) ?? 'No rule is selected.'
  }
  const suggestion = selectedSuggestion(inventory, view)
  return (suggestion && onlyRule(inventory, suggestion)) ?? GONE_RULE
}

/** Refuses the compliance filter and the useful sort while no rule has grades, unless one of them is on. */
const needsGrades = (view: ViewState, inventory: Inventory) =>
  view.complianceFilter !== 'all' || view.byUseful || inventory.rules.some(rule => rule.graded) ? '' : 'No rule has been graded yet.'

const ruleRefusal = (key: string) => (view: ViewState, inventory: Inventory) => {
  const rule = actionRule(view, inventory)
  return typeof rule === 'string' ? rule : ruleKeyRefusal(rule, key)
}

const withRule = (f: (view: ViewState, inventory: Inventory, rule: InventoryRule) => Result) => (view: ViewState, inventory: Inventory) =>
  f(view, inventory, actionRule(view, inventory) as InventoryRule)

const suggestionOf = (view: ViewState, inventory: Inventory) => selectedSuggestion(inventory, view)!

const nextOption = (options: string[], current: string) => options[(options.indexOf(current) + 1) % options.length]!

const surfacesInUse = (inventory: Inventory) => sortedUnique(inventory.rules.flatMap(rule => rule.surfaces))

const viewed = (begin: (view: ViewState, inventory: Inventory, ids: string[]) => ViewState) => (view: ViewState, inventory: Inventory, ids: string[]) =>
  none(begin(view, inventory, ids))

const statusAt = (view: ViewState) => STATUS_FILTERS.findIndex(filter => filter.name === view.statusFilter)

export const ACTIONS: Action[] = [
  {
    key: 'c',
    hint: 'keep selected',
    menu: '',
    on: ['conflict'],
    single: true,
    run: (view, inventory) => {
      const kept = suggestionOf(view, inventory).rule_ids[view.member]
      return kept ? { view, op: { type: 'resolve', id: kept } } : none(view)
    },
  },
  {
    key: 'tab',
    hint: 'next member',
    menu: '',
    on: ['conflict'],
    run: (view, inventory) => none({ ...view, member: (view.member + 1) % Math.max(1, suggestionOf(view, inventory).rule_ids.length) }),
  },
  {
    key: 'm',
    hint: 'merge',
    menu: 'Merge',
    on: ['duplicate'],
    single: true,
    run: (view, inventory) => {
      const suggestion = suggestionOf(view, inventory)
      const prefill = suggestion.scope_kind ? { kind: suggestion.scope_kind, repoKey: suggestion.repo_key ?? '' } : null
      return none(startMerge(view, inventory, suggestion.rule_ids, suggestion.retain_id ?? '', prefill))
    },
  },
  {
    key: 'd',
    hint: 'keep separate',
    menu: 'Keep separate',
    on: ['duplicate'],
    batch: { fits: fitsKind('duplicate'), begin: viewed(separateBatch) },
    run: (view, inventory) => ({ view, op: { type: 'separate', ids: [...suggestionOf(view, inventory).rule_ids] } }),
  },
  {
    key: 'n',
    hint: 'new rule',
    menu: 'New rule',
    on: ['observation'],
    single: true,
    run: (view, inventory) => none(startCreate(view, inventory, suggestionOf(view, inventory).observation_id ?? '')),
  },
  {
    key: 'i',
    hint: 'ignore',
    menu: 'Ignore',
    on: ['observation'],
    batch: { fits: fitsKind('observation'), begin: viewed(ignoreBatch) },
    run: (view, inventory) => ({ view, op: { type: 'ignore', id: suggestionOf(view, inventory).observation_id ?? '' } }),
  },
  {
    key: 'a',
    hint: 'accept',
    menu: 'Accept',
    on: ['stale_candidate', 'rule'],
    refusal: ruleRefusal('a'),
    batch: { fits: fitsRule('a'), begin: viewed(ruleBatch('accept', 'Accepting %d of %d…', 'Accepted %d')) },
    run: withRule((view, _, rule) => ({ view, op: { type: 'accept', id: rule.id } })),
  },
  {
    key: 'g',
    hint: 'rescope',
    menu: 'Rescope',
    on: ['rule'],
    refusal: ruleRefusal('g'),
    batch: { fits: fitsRule('g'), begin: viewed(startRescopeBatch) },
    run: withRule((view, inventory, rule) => {
      const scopes = scopeChoices(inventory)
      return none({ ...view, mode: 'rescope', form: { ...blankForm('rescope'), ruleId: rule.id, scopes, choice: scopeIndex(scopes, scopeOf(rule)) } })
    }),
  },
  {
    key: 'e',
    hint: 'edit',
    menu: 'Edit directive',
    on: ['rule'],
    refusal: ruleRefusal('e'),
    single: true,
    run: withRule((view, _, rule) => none({ ...view, mode: 'editDirective', form: { ...blankForm('edit'), ruleId: rule.id }, draft: rule.directive })),
  },
  {
    key: 'E',
    hint: 'example',
    menu: 'Example',
    on: ['rule'],
    refusal: ruleRefusal('E'),
    single: true,
    run: withRule((view, _, rule) => none(startExample(view, rule))),
  },
  {
    key: 's',
    hint: 'surfaces',
    menu: 'Surfaces',
    on: ['rule'],
    refusal: ruleRefusal('s'),
    single: true,
    run: withRule((view, inventory, rule) =>
      none({ ...view, mode: 'surfaces', form: { ...blankForm('surfaces'), ruleId: rule.id, options: [...inventory.surfaces], checked: sortedUnique(rule.surfaces) } }),
    ),
  },
  {
    key: 'p',
    hint: 'pin',
    menu: 'Pin',
    on: ['rule'],
    refusal: ruleRefusal('p'),
    batch: { fits: fitsRule('p'), narrow: pinNarrowed, begin: viewed(pinBatch) },
    labels: (view, inventory) => {
      const marked = marksOf(view).length > 0
      const unpins = marked ? unpinsMarked(view, inventory) : selectedRule(inventory, view)?.is_pinned
      return unpins ? { hint: 'unpin', menu: 'Unpin' } : { hint: 'pin', menu: 'Pin' }
    },
    run: withRule((view, _, rule) => ({ view, op: { type: rule.is_pinned ? 'unpin' : 'pin', id: rule.id } })),
  },
  {
    key: 'x',
    hint: 'retire',
    menu: 'Retire',
    on: ['stale_candidate', 'rule'],
    refusal: ruleRefusal('x'),
    batch: { fits: fitsRule('x'), begin: (view, _, ids) => none(startRetireBatch(view, ids)) },
    run: withRule((view, _, rule) => none({ ...view, mode: 'confirm', form: { ...blankForm('retire'), ruleId: rule.id, choice: CONFIRM_NO } })),
  },
  {
    key: 'u',
    hint: 'restore',
    menu: 'Restore',
    on: ['rule'],
    refusal: ruleRefusal('u'),
    batch: { fits: fitsRule('u'), begin: viewed(ruleBatch('restore', 'Restoring %d of %d…', 'Restored %d')) },
    run: withRule((view, _, rule) => ({ view, op: { type: 'restore', id: rule.id } })),
  },
  {
    key: 'z',
    hint: 'mute',
    menu: 'Mute',
    on: ['rule'],
    single: true,
    refusal: (view, inventory) => {
      const rule = actionRule(view, inventory)
      return typeof rule === 'string' ? rule : rule.pack ? '' : 'Only a pack rule can be muted.'
    },
    labels: (view, inventory) => (selectedRule(inventory, view)?.is_muted ? { hint: 'unmute', menu: 'Unmute' } : { hint: 'mute', menu: 'Mute' }),
    run: withRule((view, _, rule) => ({ view, op: { type: rule.is_muted ? 'unmute' : 'mute', pack: rule.pack ?? '', id: rule.id } })),
  },
  {
    key: 'd',
    hint: 'disable',
    menu: 'Disable',
    on: ['pack'],
    refusal: (view, inventory) => {
      const pack = selectedPack(inventory, view)
      if (!pack) return 'No pack is selected.'
      return pack.source ? '' : 'Only a pack installed from a source can be turned off; remove it with hunkyard preferences pack remove.'
    },
    labels: (view, inventory) => (selectedPack(inventory, view)?.disabled ? { hint: 'enable', menu: 'Enable' } : { hint: 'disable', menu: 'Disable' }),
    run: (view, inventory) => {
      const pack = selectedPack(inventory, view)!
      return { view, op: { type: pack.disabled ? 'enable' : 'disable', pack: pack.name } }
    },
  },
  {
    key: ' ',
    hint: 'mark',
    menu: 'Mark',
    on: ['suggestion', 'rule'],
    refusal: (view, inventory) => (selectedId(view, inventory) === undefined ? 'Nothing is selected.' : ''),
    labels: (view, inventory) => (isMarked(view, selectedId(view, inventory) ?? '') ? { hint: 'unmark', menu: 'Unmark' } : { hint: 'mark', menu: 'Mark' }),
    run: (view, inventory) => none(toggledMark(view, inventory, cursorOf(view))),
  },
  { key: 'esc', hint: 'clear marks', menu: 'Clear marks', on: ['marks'], run: view => none(clearedMarks(view)) },
  {
    key: 'm',
    hint: 'merge',
    menu: 'Merge',
    on: ['rule'],
    refusal: (view, inventory) => ruleRefusal('m')(view, inventory) || MERGE_NEEDS_TWO,
    batch: { fits: fitsRule('m'), minimum: 2, begin: viewed(startMarkedMerge) },
    run: view => none(view),
  },
  {
    key: 'A',
    hint: 'ask Claude',
    menu: 'Ask Claude',
    on: ['suggestion'],
    batch: { fits: fitsKind('suggestion'), begin: (view, _, keys) => ({ view, op: { type: 'ask', keys } }) },
    run: (view, inventory) => ({ view, op: { type: 'ask', keys: [suggestionOf(view, inventory).key] } }),
  },
  { key: 'n', hint: 'new rule', menu: 'New rule', on: ['rules'], run: (view, inventory) => none(startCreate(view, inventory, '')) },
  {
    key: 'P',
    hint: 'polish',
    menu: 'Polish',
    on: ['rules'],
    labels: view => ({ hint: 'polish', menu: `Polish: ${view.scopeFilter === '' ? 'all scopes' : repoShortName(view.scopeFilter)}` }),
    run: view => ({ view, op: { type: 'polish', scope: view.scopeFilter } }),
  },
  {
    key: 'C',
    hint: 'compliance',
    menu: 'Compliance',
    on: ['rules'],
    cycles: true,
    refusal: needsGrades,
    labels: view => ({ hint: 'compliance', menu: `Compliance: ${view.complianceFilter}` }),
    run: view => {
      const at = COMPLIANCE_FILTERS.findIndex(filter => filter.name === view.complianceFilter)
      return none({ ...view, complianceFilter: COMPLIANCE_FILTERS[(at + 1) % COMPLIANCE_FILTERS.length]!.name, ruleCursor: 0 })
    },
  },
  {
    key: 'U',
    hint: 'sort by useful',
    menu: 'Sort by useful',
    on: ['rules'],
    cycles: true,
    refusal: needsGrades,
    labels: view => (view.byUseful ? { hint: 'sort scope', menu: 'Sort: by useful' } : { hint: 'sort useful', menu: 'Sort: by scope' }),
    run: view => none({ ...view, byUseful: !view.byUseful, ruleCursor: 0 }),
  },
  {
    key: 't',
    hint: 'status',
    menu: 'Status',
    on: ['filter'],
    cycles: true,
    labels: view => ({ hint: 'status', menu: `Status: ${view.statusFilter}` }),
    run: view => none({ ...view, statusFilter: STATUS_FILTERS[(statusAt(view) + 1) % STATUS_FILTERS.length]!.name, ruleCursor: 0 }),
  },
  {
    key: 'o',
    hint: 'scope',
    menu: 'Scope',
    on: ['filter'],
    cycles: true,
    labels: view => ({ hint: 'scope', menu: `Scope: ${view.scopeFilter === '' ? 'all' : repoShortName(view.scopeFilter)}` }),
    run: (view, inventory) => none({ ...view, scopeFilter: nextOption(['', 'global', ...inventory.repositories], view.scopeFilter), ruleCursor: 0 }),
  },
  {
    key: 'f',
    hint: 'surface',
    menu: 'Surface',
    on: ['filter'],
    cycles: true,
    labels: view => ({ hint: 'surface', menu: `Surface: ${view.surfaceFilter || 'all'}` }),
    run: (view, inventory) => none({ ...view, surfaceFilter: nextOption(['', ...surfacesInUse(inventory)], view.surfaceFilter), ruleCursor: 0 }),
  },
  {
    key: 'b',
    hint: 'pack',
    menu: 'Pack',
    on: ['filter'],
    cycles: true,
    refusal: (view, inventory) => (view.packFilter === '' && packsInUse(inventory).length === 0 ? 'No rule comes from a pack.' : ''),
    labels: (view, inventory) => ({ hint: 'pack', menu: `Pack: ${packName(inventory, view.packFilter)}` }),
    run: (view, inventory) => none({ ...view, packFilter: nextOption(['', ...packsInUse(inventory)], view.packFilter), ruleCursor: 0 }),
  },
  {
    key: 'L',
    hint: 'layer',
    menu: 'Layer',
    on: ['filter'],
    cycles: true,
    refusal: (view, inventory) => (view.layerFilter === '' && layersInUse(inventory).length < 2 ? 'Every rule ranks in one layer.' : ''),
    labels: view => ({ hint: 'layer', menu: `Layer: ${layerName(view.layerFilter)}` }),
    run: (view, inventory) => none({ ...view, layerFilter: nextOption(['', ...layersInUse(inventory)], view.layerFilter), ruleCursor: 0 }),
  },
  {
    key: '/',
    hint: 'search',
    menu: 'Search',
    on: ['filter'],
    run: view => none({ ...view, mode: 'search', form: blankForm('search'), draft: view.search }),
  },
  { key: '1', hint: 'suggestions', menu: '', on: ['anywhere'], run: view => none({ ...view, tab: 'suggestions' }) },
  { key: '2', hint: 'rules', menu: '', on: ['anywhere'], run: view => none({ ...view, tab: 'rules' }) },
  { key: '3', hint: 'packs', menu: '', on: ['anywhere'], run: view => none({ ...view, tab: 'packs' }) },
  { key: 'r', hint: 'reload', menu: 'Reload', on: ['anywhere'], run: view => ({ view, op: { type: 'reload' } }) },
  { key: '?', hint: 'help', menu: 'Help', on: ['anywhere'], run: view => none({ ...view, mode: 'help' }) },
]

export function itemContexts(view: ViewState, inventory: Inventory): Context[] {
  const marks: Context[] = marksOf(view).length > 0 ? ['marks'] : []
  if (view.tab === 'rules') return ['rule', ...marks]
  if (view.tab === 'packs') return selectedPack(inventory, view) ? ['pack'] : []
  const suggestion = selectedSuggestion(inventory, view)
  return suggestion ? [suggestion.kind, 'suggestion', ...marks] : marks
}

const viewContexts = (view: ViewState): Context[] => (view.tab === 'rules' ? ['rules', 'filter', 'anywhere'] : ['anywhere'])

export const actionsIn = (contexts: Context[]) => ACTIONS.filter(action => action.on.some(on => contexts.includes(on)))

export const applies = (action: Action, view: ViewState, inventory: Inventory) => !action.refusal || action.refusal(view, inventory) === ''

export const labelsOf = (action: Action, view: ViewState, inventory: Inventory): Labels => action.labels?.(view, inventory) ?? action

const SUGGESTION_KINDS: Context[] = ['conflict', 'duplicate', 'observation', 'stale_candidate', 'suggestion']

export const batchActions = (view: ViewState) => actionsIn(view.tab === 'suggestions' ? SUGGESTION_KINDS : view.tab === 'rules' ? ['rule'] : []).filter(action => action.batch)

export function fitting(view: ViewState, inventory: Inventory, action: Action): string[] {
  const batch = action.batch!
  const fits = markedInOrder(view, inventory).filter(id => batch.fits(view, inventory, id))
  return batch.narrow ? batch.narrow(view, inventory, fits) : fits
}

export const offered = (view: ViewState, inventory: Inventory, action: Action) => fitting(view, inventory, action).length >= (action.batch?.minimum ?? 1)

function startBatch(view: ViewState, inventory: Inventory, action: Action): Result {
  const ids = fitting(view, inventory, action)
  if (ids.length === 0) {
    return none({ ...view, message: `${labelsOf(action, view, inventory).menu} fits none of the ${marksOf(view).length} marked.` })
  }
  return action.batch!.begin(view, inventory, ids)
}

export function actionFor(view: ViewState, inventory: Inventory, key: string): Action | undefined {
  const found = actionsIn([...itemContexts(view, inventory), ...viewContexts(view)])
  const marked = marksOf(view).length > 0 ? batchActions(view) : []
  return [...marked, ...found].find(action => action.key === key)
}

export function dispatch(view: ViewState, inventory: Inventory, key: string): Result {
  const action = actionFor(view, inventory, key)
  if (!action) {
    const hasNoSuggestions = view.tab === 'suggestions' && inventory.suggestions.length === 0
    const isEmptyPacks = view.tab === 'packs' && inventory.packs.length === 0
    const message = hasNoSuggestions ? 'There are no suggestions.' : isEmptyPacks ? 'No packs are installed.' : `${keyDisplay(key)} does nothing here; press ? for help.`
    return none({ ...view, message })
  }
  const marked = marksOf(view).length > 0
  if (action.batch && marked) return startBatch(view, inventory, action)
  if (action.single && marked) return none({ ...view, message: singleOnly(action.menu || action.hint) })
  const refusal = action.refusal?.(view, inventory) ?? ''
  return refusal ? none({ ...view, message: refusal }) : action.run(view, inventory)
}

export type MenuItem = {
  label: string
  key: string
  shortcut: string
  member: number
  stays: boolean
}

const rowOf = (action: Action, view: ViewState, inventory: Inventory): MenuItem => ({
  label: labelsOf(action, view, inventory).menu,
  key: action.key,
  shortcut: action.key,
  member: -1,
  stays: action.cycles ?? false,
})

const rowsOf = (actions: Action[], view: ViewState, inventory: Inventory) =>
  actions.filter(action => action.menu !== '' && applies(action, view, inventory)).map(action => rowOf(action, view, inventory))

function markedMenuItems(view: ViewState, inventory: Inventory): MenuItem[] {
  const counted = batchActions(view)
    .filter(action => offered(view, inventory, action))
    .map(action => {
      const row = rowOf(action, view, inventory)
      return { ...row, label: `${row.label} ${fitting(view, inventory, action).length} marked` }
    })
  return [...counted, ...actionsIn(['marks']).map(action => rowOf(action, view, inventory))]
}

export function menuItems(view: ViewState, inventory: Inventory): { items: MenuItem[]; viewStart: number; readOnly: boolean } {
  if (marksOf(view).length > 0) {
    const marked = markedMenuItems(view, inventory)
    return { items: [...marked, ...rowsOf(actionsIn(viewContexts(view)), view, inventory)], viewStart: marked.length, readOnly: false }
  }
  const items: MenuItem[] = []
  const suggestion = view.tab === 'suggestions' ? selectedSuggestion(inventory, view) : undefined
  if (suggestion?.kind === 'conflict') {
    suggestion.rule_ids.forEach((id, member) => {
      items.push({ label: `Keep: ${flat(ruleById(inventory, id)?.directive ?? id)}`, key: 'c', shortcut: '', member, stays: false })
    })
  }
  const rule = view.tab === 'rules' ? selectedRule(inventory, view) : undefined
  items.push(...rowsOf(actionsIn(itemContexts(view, inventory)), view, inventory))
  const viewStart = items.length
  items.push(...rowsOf(actionsIn(viewContexts(view)), view, inventory))
  return { items, viewStart, readOnly: rule !== undefined && !rule.is_editable }
}
