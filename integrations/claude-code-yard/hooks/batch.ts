// Mirrors internal/yardtui/batch.go; the hooks module runs the commands.

import type { BatchItem, Inventory, Scope, ViewState } from '../types'
import { markedRule, markedSuggestion, marksOf } from './marks'
import { ruleKeyRefusal, sameScope, scopeName, scopeOf } from './selection'

export const STOPPING_MESSAGE = 'Stopping after this item…'

const counted = (template: string, ...numbers: number[]) => numbers.reduce((text, number) => text.replace('%d', String(number)), template)

export function runBatch(view: ViewState, doing: string, done: string, items: BatchItem[]): ViewState {
  return {
    ...view,
    mode: 'browse',
    form: null,
    draft: '',
    menuCursor: 0,
    message: '',
    batch: { doing, done, items, current: '', total: items.length, skipped: marksOf(view).length - items.length, applied: 0, refused: 0, refusal: '', handled: [], stopping: false },
  }
}

export function nextBatchItem(view: ViewState): { view: ViewState; item: BatchItem | null } {
  const batch = view.batch
  const [item, ...rest] = batch?.items ?? []
  if (!batch || !item || batch.stopping) return { view, item: null }
  return { view: { ...view, message: counted(batch.doing, batch.total - rest.length, batch.total), batch: { ...batch, items: rest, current: item.id } }, item }
}

export function batchItemDone(view: ViewState, refusal: string): ViewState {
  const batch = view.batch
  if (!batch) return view
  if (refusal !== '') return { ...view, batch: { ...batch, refused: batch.refused + 1, refusal: batch.refusal || refusal } }
  return { ...view, batch: { ...batch, applied: batch.applied + 1, handled: [...batch.handled, batch.current] } }
}

export const stoppedBatch = (view: ViewState, message: string): ViewState => (view.batch ? { ...view, message, batch: { ...view.batch, stopping: true } } : view)

export function batchFinished(view: ViewState): ViewState {
  const batch = view.batch
  if (!batch) return view
  const kept = (marks: string[]) => marks.filter(id => !batch.handled.includes(id))
  let sentence = counted(batch.done, batch.applied)
  if (batch.skipped > 0) sentence += `, skipped ${batch.skipped}`
  if (batch.refused > 0) sentence += `; ${batch.refused} refused: ${batch.refusal.replace(/\.+$/, '')}`
  sentence += '.'
  if (batch.stopping && batch.items.length > 0) sentence = `Stopped. ${sentence}`
  return { ...view, batch: null, message: sentence, marks: { ...view.marks, suggestions: kept(view.marks.suggestions), rules: kept(view.marks.rules) } }
}

export const singleOnly = (label: string) => `${label.charAt(0).toUpperCase()}${label.slice(1)} works on one item at a time; esc clears the marks.`

export type Fits = (view: ViewState, inventory: Inventory, id: string) => boolean

export const fitsRule =
  (key: string): Fits =>
  (view, inventory, id) => {
    const rule = markedRule(view, inventory, id)
    return rule !== undefined && ruleKeyRefusal(rule, key) === ''
  }

export const fitsKind =
  (kind: string): Fits =>
  (view, inventory, key) => {
    const suggestion = markedSuggestion(view, inventory, key)
    return suggestion !== undefined && (kind === 'suggestion' || suggestion.kind === kind)
  }

export function pinNarrowed(view: ViewState, inventory: Inventory, ids: string[]): string[] {
  const unpinned = ids.filter(id => !markedRule(view, inventory, id)?.is_pinned)
  return unpinned.length > 0 ? unpinned : ids
}

export const unpinsMarked = (view: ViewState, inventory: Inventory) =>
  !marksOf(view).some(id => {
    const rule = markedRule(view, inventory, id)
    return rule !== undefined && ruleKeyRefusal(rule, 'p') === '' && !rule.is_pinned
  })

type RuleCommand = 'accept' | 'pin' | 'unpin' | 'retire' | 'restore'

export const ruleBatch = (command: RuleCommand, doing: string, done: string) => (view: ViewState, inventory: Inventory, ids: string[]) =>
  runBatch(
    view,
    doing,
    done,
    ids.flatMap(id => {
      const rule = markedRule(view, inventory, id)
      return rule ? [{ id, op: { type: command, id: rule.id } }] : []
    }),
  )

export const retireBatch = ruleBatch('retire', 'Retiring %d of %d…', 'Retired %d')

export function pinBatch(view: ViewState, inventory: Inventory, ids: string[]): ViewState {
  if (markedRule(view, inventory, ids[0] ?? '')?.is_pinned) return ruleBatch('unpin', 'Unpinning %d of %d…', 'Unpinned %d')(view, inventory, ids)
  return ruleBatch('pin', 'Pinning %d of %d…', 'Pinned %d')(view, inventory, ids)
}

export function rescopeBatch(view: ViewState, inventory: Inventory, ids: string[], chosen: Scope): ViewState {
  const items = ids.flatMap((id): BatchItem[] => {
    const rule = markedRule(view, inventory, id)
    if (!rule || sameScope(scopeOf(rule), chosen)) return []
    return [{ id, op: { type: 'rescope', id: rule.id, scope: chosen.kind, ...(chosen.kind === 'repository' ? { repoKey: chosen.repoKey } : {}) } }]
  })
  if (items.length === 0) {
    return { ...view, mode: 'browse', form: null, message: `Every marked rule is ${scopeName(chosen)} already.` }
  }
  return runBatch(view, 'Rescoping %d of %d…', 'Rescoped %d', items)
}

export const ignoreBatch = (view: ViewState, inventory: Inventory, keys: string[]) =>
  runBatch(
    view,
    'Ignoring %d of %d…',
    'Ignored %d',
    keys.map(key => ({ id: key, op: { type: 'ignore', id: markedSuggestion(view, inventory, key)?.observation_id ?? '' } })),
  )

export const separateBatch = (view: ViewState, inventory: Inventory, keys: string[]) =>
  runBatch(
    view,
    'Keeping %d of %d separate…',
    'Kept %d separate',
    keys.map(key => ({ id: key, op: { type: 'separate', ids: [...(markedSuggestion(view, inventory, key)?.rule_ids ?? [])] } })),
  )
