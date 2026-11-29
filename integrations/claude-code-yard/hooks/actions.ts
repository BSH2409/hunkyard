// The one table of what browse mode does, and the actions menu built from
// it. A key runs its action; the item keys, the footer and help show its
// hint; the menu shows its menu label. Mirrors internal/yardtui/actions.go
// and menu.go, less what the pane has no counterpart for: `Quit`, and
// `Auto resolve` and `Resolve all`, where the pane has `A` to ask Claude.
// The terminal's `P` runs a polish itself; the pane's asks Claude for one.

import type { Inventory, InventoryRule, Suggestion, ViewState } from '../types'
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
  toggled,
} from './forms'
import {
  STATUS_FILTERS,
  onlyRule,
  repoShortName,
  ruleById,
  ruleKeyRefusal,
  scopeChoices,
  scopeOf,
  selectedRule,
  selectedSuggestion,
  sortedUnique,
} from './selection'
import { flat, keyDisplay } from './text'

/** Where an action applies: an inbox kind, any inbox item, the selected rule, the Rules tab as a whole, its filters, or anywhere. */
export type Context = Suggestion['kind'] | 'suggestion' | 'rule' | 'rules' | 'filter' | 'anywhere'

type Labels = { hint: string; menu: string }

export type Action = {
  key: string
  hint: string
  /** The menu row's label; '' keeps the action out of the menu. */
  menu: string
  on: Context[]
  /** A filter that steps through its values: its menu row leaves the menu open. */
  cycles?: boolean
  /** Why it cannot run now, or ''; absent when it always can. */
  refusal?: (view: ViewState, inventory: Inventory) => string
  /** Labels that follow the state; absent keeps hint and menu. */
  labels?: (view: ViewState, inventory: Inventory) => Labels
  run: (view: ViewState, inventory: Inventory) => Result
}

/** The rule a rule action changes: the selected rule on the Rules tab, a stale candidate's rule in the inbox; else why there is none. */
function actionRule(view: ViewState, inventory: Inventory): InventoryRule | string {
  if (view.tab === 'rules') {
    return selectedRule(inventory, view) ?? 'No rule is selected.'
  }
  const suggestion = selectedSuggestion(inventory, view)
  return (suggestion && onlyRule(inventory, suggestion)) ?? GONE_RULE
}

const ruleRefusal = (key: string) => (view: ViewState, inventory: Inventory) => {
  const rule = actionRule(view, inventory)
  return typeof rule === 'string' ? rule : ruleKeyRefusal(rule, key)
}

/** Runs f on the rule the action changes; its refusal has made sure there is one. */
const withRule = (f: (view: ViewState, inventory: Inventory, rule: InventoryRule) => Result) => (view: ViewState, inventory: Inventory) =>
  f(view, inventory, actionRule(view, inventory) as InventoryRule)

/** The selected inbox item; the action's context has made sure there is one. */
const suggestionOf = (view: ViewState, inventory: Inventory) => selectedSuggestion(inventory, view)!

const nextOption = (options: string[], current: string) => options[(options.indexOf(current) + 1) % options.length]!

/** Every surface some rule has, sorted. */
const surfacesInUse = (inventory: Inventory) => sortedUnique(inventory.rules.flatMap(rule => rule.surfaces))

const statusAt = (view: ViewState) => STATUS_FILTERS.findIndex(filter => filter.name === view.statusFilter)

/** Every action, in the order the item keys, the footer, the menu and help list them. */
export const ACTIONS: Action[] = [
  {
    key: 'c',
    hint: 'keep selected',
    menu: '',
    on: ['conflict'],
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
    run: (view, inventory) => ({ view, op: { type: 'separate', ids: [...suggestionOf(view, inventory).rule_ids] } }),
  },
  {
    key: 'n',
    hint: 'new rule',
    menu: 'New rule',
    on: ['observation'],
    run: (view, inventory) => none(startCreate(view, inventory, suggestionOf(view, inventory).observation_id ?? '')),
  },
  {
    key: 'i',
    hint: 'ignore',
    menu: 'Ignore',
    on: ['observation'],
    run: (view, inventory) => ({ view, op: { type: 'ignore', id: suggestionOf(view, inventory).observation_id ?? '' } }),
  },
  {
    key: 'a',
    hint: 'accept',
    menu: 'Accept',
    on: ['stale_candidate', 'rule'],
    refusal: ruleRefusal('a'),
    run: withRule((view, _, rule) => ({ view, op: { type: 'accept', id: rule.id } })),
  },
  {
    key: 'g',
    hint: 'rescope',
    menu: 'Rescope',
    on: ['rule'],
    refusal: ruleRefusal('g'),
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
    run: withRule((view, _, rule) => none({ ...view, mode: 'editDirective', form: { ...blankForm('edit'), ruleId: rule.id }, draft: rule.directive })),
  },
  {
    key: 'E',
    hint: 'example',
    menu: 'Example',
    on: ['rule'],
    refusal: ruleRefusal('E'),
    run: withRule((view, _, rule) => none(startExample(view, rule))),
  },
  {
    key: 's',
    hint: 'surfaces',
    menu: 'Surfaces',
    on: ['rule'],
    refusal: ruleRefusal('s'),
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
    labels: (view, inventory) => (selectedRule(inventory, view)?.is_pinned ? { hint: 'unpin', menu: 'Unpin' } : { hint: 'pin', menu: 'Pin' }),
    run: withRule((view, _, rule) => ({ view, op: { type: rule.is_pinned ? 'unpin' : 'pin', id: rule.id } })),
  },
  {
    key: 'x',
    hint: 'retire',
    menu: 'Retire',
    on: ['stale_candidate', 'rule'],
    refusal: ruleRefusal('x'),
    run: withRule((view, _, rule) => none({ ...view, mode: 'confirm', form: { ...blankForm('retire'), ruleId: rule.id, choice: CONFIRM_NO } })),
  },
  {
    key: 'u',
    hint: 'restore',
    menu: 'Restore',
    on: ['rule'],
    refusal: ruleRefusal('u'),
    run: withRule((view, _, rule) => ({ view, op: { type: 'restore', id: rule.id } })),
  },
  {
    key: ' ',
    hint: 'mark',
    menu: 'Mark for merge',
    on: ['rule'],
    refusal: ruleRefusal(' '),
    labels: (view, inventory) =>
      view.marked.includes(selectedRule(inventory, view)?.id ?? '') ? { hint: 'unmark', menu: 'Unmark' } : { hint: 'mark', menu: 'Mark for merge' },
    run: withRule((view, _, rule) => none({ ...view, marked: toggled(view.marked, rule.id) })),
  },
  {
    key: 'm',
    hint: 'merge',
    menu: 'Merge marked',
    on: ['rule'],
    refusal: (view, inventory) => ruleRefusal('m')(view, inventory) || (view.marked.length < 2 ? MERGE_NEEDS_TWO : ''),
    labels: view => ({ hint: 'merge', menu: `Merge marked (${view.marked.length})` }),
    run: (view, inventory) => none(startMarkedMerge(view, inventory)),
  },
  {
    key: 'A',
    hint: 'ask Claude',
    menu: 'Ask Claude',
    on: ['suggestion'],
    run: (view, inventory) => ({ view, op: { type: 'ask', key: suggestionOf(view, inventory).key } }),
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
    key: '/',
    hint: 'search',
    menu: 'Search',
    on: ['filter'],
    run: view => none({ ...view, mode: 'search', form: blankForm('search'), draft: view.search }),
  },
  { key: '1', hint: 'inbox', menu: '', on: ['anywhere'], run: view => none({ ...view, tab: 'inbox' }) },
  { key: '2', hint: 'rules', menu: '', on: ['anywhere'], run: view => none({ ...view, tab: 'rules' }) },
  { key: 'r', hint: 'reload', menu: 'Reload', on: ['anywhere'], run: view => ({ view, op: { type: 'reload' } }) },
  { key: '?', hint: 'help', menu: 'Help', on: ['anywhere'], run: view => none({ ...view, mode: 'help' }) },
]

/** Where the selected item's actions apply. */
export function itemContexts(view: ViewState, inventory: Inventory): Context[] {
  if (view.tab === 'rules') return ['rule']
  const suggestion = selectedSuggestion(inventory, view)
  return suggestion ? [suggestion.kind, 'suggestion'] : []
}

/** Where the tab's own actions apply. */
const viewContexts = (view: ViewState): Context[] => (view.tab === 'rules' ? ['rules', 'filter', 'anywhere'] : ['anywhere'])

/** The actions that apply in any of contexts, in table order. */
export const actionsIn = (contexts: Context[]) => ACTIONS.filter(action => action.on.some(on => contexts.includes(on)))

export const applies = (action: Action, view: ViewState, inventory: Inventory) => !action.refusal || action.refusal(view, inventory) === ''

export const labelsOf = (action: Action, view: ViewState, inventory: Inventory): Labels => action.labels?.(view, inventory) ?? action

/** The action key is the shortcut of where the selection is. */
export function actionFor(view: ViewState, inventory: Inventory, key: string): Action | undefined {
  return actionsIn([...itemContexts(view, inventory), ...viewContexts(view)]).find(action => action.key === key)
}

/** Runs the action key is the shortcut of, or says why it cannot. */
export function dispatch(view: ViewState, inventory: Inventory, key: string): Result {
  const action = actionFor(view, inventory, key)
  if (!action) {
    const isEmptyInbox = view.tab === 'inbox' && inventory.suggestions.length === 0
    return none({ ...view, message: isEmptyInbox ? 'The inbox is empty.' : `${keyDisplay(key)} does nothing here; press ? for help.` })
  }
  const refusal = action.refusal?.(view, inventory) ?? ''
  return refusal ? none({ ...view, message: refusal }) : action.run(view, inventory)
}

// ── The menu ────────────────────────────────────────────────────────────

/** One row of the actions menu: running it dispatches key, as pressing that key would. */
export type MenuItem = {
  label: string
  key: string
  /** The key shown at the right; '' on a conflict's Keep rows. */
  shortcut: string
  /** The conflict member a Keep row keeps; -1 on every other row. */
  member: number
  /** A filter that cycles: running it leaves the menu open. */
  stays: boolean
}

/**
 * The menu's rows: the item's actions, then from viewStart the tab's.
 * readOnly is set for an imported rule, whose actions give way to a note.
 */
export function menuItems(view: ViewState, inventory: Inventory): { items: MenuItem[]; viewStart: number; readOnly: boolean } {
  const items: MenuItem[] = []
  const suggestion = view.tab === 'inbox' ? selectedSuggestion(inventory, view) : undefined
  if (suggestion?.kind === 'conflict') {
    suggestion.rule_ids.forEach((id, member) => {
      items.push({ label: `Keep: ${flat(ruleById(inventory, id)?.directive ?? id)}`, key: 'c', shortcut: '', member, stays: false })
    })
  }
  const rule = view.tab === 'rules' ? selectedRule(inventory, view) : undefined
  const rowsOf = (actions: Action[]) =>
    actions
      .filter(action => action.menu !== '' && applies(action, view, inventory))
      .map(action => ({ label: labelsOf(action, view, inventory).menu, key: action.key, shortcut: action.key, member: -1, stays: action.cycles ?? false }))
  items.push(...rowsOf(actionsIn(itemContexts(view, inventory))))
  const viewStart = items.length
  items.push(...rowsOf(actionsIn(viewContexts(view))))
  return { items, viewStart, readOnly: rule !== undefined && !rule.is_editable }
}
