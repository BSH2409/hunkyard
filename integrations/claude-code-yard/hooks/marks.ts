// Marks: each tab's marked rows, a run marked with shift held, and the
// marked items in the order a batch works on them. Mirrors
// internal/yardtui/selection.go.

import type { Inventory, InventoryRule, Suggestion, ViewState } from '../types'
import { movedCursor, onlyRule, ruleById, sortedUnique, toggled, visibleRules } from './selection'

/**
 * The keys that move the cursor and mark the rows passed, and the move each
 * makes; J and K are for keyboards whose shifted arrows do not arrive.
 */
export const RANGE_MOVES: Readonly<Record<string, string>> = {
  'shift+down': 'down',
  J: 'down',
  'shift+up': 'up',
  K: 'up',
  'shift+pgdn': 'pgdn',
  'shift+pgup': 'pgup',
  'shift+end': 'end',
  'shift+home': 'home',
}

/** The current tab's marks. */
export const marksOf = (view: ViewState) => view.marks[view.tab]

export const isMarked = (view: ViewState, id: string) => marksOf(view).includes(id)

const withMarks = (view: ViewState, marked: string[]): ViewState => ({ ...view, marks: { ...view.marks, [view.tab]: marked } })

/** What each row of the current tab's list stands for: a suggestion's key, a rule's ID or a pack's name, in list order. */
export function rowIds(view: ViewState, inventory: Inventory): string[] {
  if (view.tab === 'rules') return visibleRules(inventory, view).map(rule => rule.id)
  if (view.tab === 'packs') return inventory.packs.map(pack => pack.name)
  return inventory.suggestions.map(suggestion => suggestion.key)
}

export const cursorOf = (view: ViewState) => (view.tab === 'rules' ? view.ruleCursor : view.tab === 'packs' ? view.packCursor : view.suggestionCursor)

export function withCursor(view: ViewState, cursor: number): ViewState {
  if (view.tab === 'rules') return { ...view, ruleCursor: cursor }
  if (view.tab === 'packs') return { ...view, packCursor: cursor }
  return { ...view, suggestionCursor: cursor, member: 0 }
}

/** What the selected row marks, or undefined without one. */
export const selectedId = (view: ViewState, inventory: Inventory): string | undefined => rowIds(view, inventory)[cursorOf(view)]

/** Marks or unmarks row index of the current tab; a run ends. */
export function toggledMark(view: ViewState, inventory: Inventory, index: number): ViewState {
  const id = rowIds(view, inventory)[index]
  return id === undefined ? view : withMarks({ ...view, range: null }, toggled(marksOf(view), id))
}

/**
 * Moves the cursor as move does and marks the rows from where the run
 * started to the cursor, on top of the marks the run started with, so
 * moving back over a run unmarks it again.
 */
export function extended(view: ViewState, inventory: Inventory, move: string): ViewState {
  const ids = rowIds(view, inventory)
  if (ids.length === 0) return view
  const range = view.range ?? { anchor: cursorOf(view), base: marksOf(view) }
  const cursor = movedCursor(cursorOf(view), ids.length, move)
  const [low, high] = [Math.min(range.anchor, cursor), Math.max(range.anchor, cursor)]
  return withCursor(withMarks({ ...view, range }, sortedUnique([...range.base, ...ids.slice(low, high + 1)])), cursor)
}

/** Unmarks every row of the current tab. */
export const clearedMarks = (view: ViewState): ViewState => withMarks({ ...view, range: null }, [])

/** Drops the marks of items the inventory no longer has, and the run, whose rows may have moved. */
export function prunedMarks(view: ViewState, inventory: Inventory): ViewState {
  const keys = new Set(inventory.suggestions.map(suggestion => suggestion.key))
  const ids = new Set(inventory.rules.map(rule => rule.id))
  return {
    ...view,
    range: null,
    marks: { suggestions: view.marks.suggestions.filter(key => keys.has(key)), rules: view.marks.rules.filter(id => ids.has(id)), packs: [] },
  }
}

/** The current tab's marks in list order; on Rules the marked rules the filters hide follow in the inventory's order. */
export function markedInOrder(view: ViewState, inventory: Inventory): string[] {
  const unlisted = new Set(marksOf(view))
  const ordered: string[] = []
  const hidden = view.tab === 'rules' ? inventory.rules.map(rule => rule.id) : []
  for (const id of [...rowIds(view, inventory), ...hidden]) {
    if (unlisted.delete(id)) ordered.push(id)
  }
  return ordered
}

export const markedSuggestion = (view: ViewState, inventory: Inventory, key: string): Suggestion | undefined =>
  view.tab === 'suggestions' ? inventory.suggestions.find(suggestion => suggestion.key === key) : undefined

/** The rule a marked item is about: the rule itself on Rules, a stale candidate's rule on Suggestions. */
export function markedRule(view: ViewState, inventory: Inventory, id: string): InventoryRule | undefined {
  if (view.tab === 'rules') return ruleById(inventory, id)
  const suggestion = markedSuggestion(view, inventory, id)
  return suggestion?.kind === 'stale_candidate' ? onlyRule(inventory, suggestion) : undefined
}
