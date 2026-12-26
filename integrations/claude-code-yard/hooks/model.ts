// The Yard pane's pure model: the view state, the inventory it reads, and
// everything that turns keys and clicks into a next view and an operation.
// It mirrors the terminal Yard (internal/yardtui); the pieces live in
// keys.ts (the reducer), actions.ts (the one table of actions and the
// menu), marks.ts (marked rows), batch.ts (an action on every marked item),
// forms.ts, lines.ts and chrome.ts (the drawing and its clickable regions),
// pointer.ts (clicks and the wheel) and commands.ts.

import type { Inventory, InventoryObservation, InventoryPack, InventoryRule, Suggestion, ViewState } from '../types'
import { menuItems } from './actions'
import { prunedMarks } from './marks'
import { clamped, visibleRules } from './selection'

export { ACTIONS, menuItems } from './actions'
export { batchFinished, batchItemDone, nextBatchItem, stoppedBatch } from './batch'
export { escapeButtonOf } from './chrome'
export { reduceKey } from './keys'
export { visibleRules } from './selection'
export { errorLinesOf, frameOf, linesOf } from './lines'
export { clicked, scrolled } from './pointer'
export { argvOf, askPromptOf, polishPromptOf } from './commands'

export const EMPTY_INVENTORY: Inventory = {
  generation_id: '',
  rules: [],
  observations: [],
  suggestions: [],
  repositories: [],
  surfaces: [],
  core_load: [],
  packs: [],
}

export function initialView(): ViewState {
  return {
    tab: 'suggestions',
    suggestionCursor: 0,
    ruleCursor: 0,
    packCursor: 0,
    member: 0,
    statusFilter: 'live',
    scopeFilter: '',
    surfaceFilter: '',
    packFilter: '',
    layerFilter: '',
    search: '',
    complianceFilter: 'all',
    byUseful: false,
    marks: { suggestions: [], rules: [], packs: [] },
    range: null,
    batch: null,
    mode: 'browse',
    menuCursor: 0,
    draft: '',
    form: null,
    message: '',
  }
}

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)

/** A list the engine may print as null (a nil Go slice) comes back as []. */
const listOf = <T>(value: unknown): T[] => (Array.isArray(value) ? (value as T[]) : [])

/** The inventory `hunkyard preferences list --json` printed, or null for anything else. */
export function parseInventory(stdout: string): Inventory | null {
  let value: unknown
  try {
    value = JSON.parse(stdout)
  } catch {
    return null
  }
  if (!isRecord(value) || !Array.isArray(value.rules) || !Array.isArray(value.suggestions)) {
    return null
  }
  return {
    generation_id: typeof value.generation_id === 'string' ? value.generation_id : '',
    rules: value.rules.filter(isRecord).map(rule => ({
      ...(rule as unknown as InventoryRule),
      surfaces: listOf(rule.surfaces),
      examples: listOf(rule.examples),
      conflicts_with: listOf(rule.conflicts_with),
      guard_ids: listOf(rule.guard_ids),
    })),
    observations: listOf<Record<string, unknown>>(value.observations)
      .filter(isRecord)
      .map(observation => ({ ...(observation as unknown as InventoryObservation), suggested_surfaces: listOf(observation.suggested_surfaces) })),
    suggestions: value.suggestions.filter(isRecord).map(suggestion => ({ ...(suggestion as unknown as Suggestion), rule_ids: listOf(suggestion.rule_ids) })),
    repositories: listOf(value.repositories),
    surfaces: listOf(value.surfaces),
    core_load: listOf(value.core_load),
    packs: listOf<Record<string, unknown>>(value.packs)
      .filter(isRecord)
      .map(pack => ({ ...(pack as unknown as InventoryPack), reach: listOf(pack.reach) })),
  }
}

/**
 * Fits the view to a newly read inventory: cursors clamped, marks of
 * vanished items dropped, a run of marks ended. An open menu or form, and a
 * batch under way, stay.
 */
export function reconcile(view: ViewState, inventory: Inventory): ViewState {
  const suggestionCursor = clamped(view.suggestionCursor, inventory.suggestions.length)
  const members = inventory.suggestions[suggestionCursor]?.rule_ids.length ?? 0
  const fitted = {
    ...prunedMarks(view, inventory),
    suggestionCursor,
    ruleCursor: clamped(view.ruleCursor, visibleRules(inventory, view).length),
    packCursor: clamped(view.packCursor, inventory.packs.length),
    member: clamped(view.member, members),
  }
  return { ...fitted, menuCursor: clamped(view.menuCursor, menuItems(fitted, inventory).items.length) }
}
