// The key reducer: browse mode, the actions menu, help, the open form, and
// a batch under way. It mirrors the terminal Yard (internal/yardtui) key
// for key.

import type { Inventory, ViewState } from '../types'
import { type MenuItem, actionFor, dispatch, menuItems } from './actions'
import { STOPPING_MESSAGE, stoppedBatch } from './batch'
import { NAMED_KEYS, type Result, none, reduceForm } from './forms'
import { RANGE_MOVES, cursorOf, extended, rowIds, withCursor } from './marks'
import { TEXT_MODES, movedCursor } from './selection'

const MOVES = new Set(['j', 'down', 'k', 'up', 'pgdn', 'pgup', 'home', 'end'])

const TAB_KEYS = new Set(['left', 'right', 'h', 'l'])

const TABS: ViewState['tab'][] = ['suggestions', 'rules', 'packs']

/** The tab step tabs away, stopping at the first and the last. */
const steppedTab = (view: ViewState, step: number): ViewState['tab'] => TABS[Math.max(0, Math.min(TABS.length - 1, TABS.indexOf(view.tab) + step))]!

/** More than one character and not a key name: text the host pasted. */
const isPaste = (key: string) => [...key].length > 1 && !NAMED_KEYS.has(key)

/**
 * Applies one key (see KeyName in types) and returns the next view and the
 * operation the key decided, if any. The view it is given is not changed.
 */
export function reduceKey(view: ViewState, inventory: Inventory, key: string): Result {
  // While a batch runs, esc stops it after the item running and every other key does nothing.
  if (view.batch) {
    return none(key === 'esc' ? stoppedBatch(view, STOPPING_MESSAGE) : view)
  }
  if (isPaste(key) && !TEXT_MODES.has(view.mode)) {
    return none(view)
  }
  const cleared = { ...view, message: '' }
  switch (view.mode) {
    case 'help':
      return none({ ...cleared, mode: 'browse' })
    case 'menu':
      return reduceMenu(cleared, inventory, key)
    case 'browse':
      return reduceBrowse(cleared, inventory, key)
  }
  return reduceForm(cleared, inventory, key)
}

/**
 * Moves the selection, marks a run of rows, opens the menu and switches
 * tabs; every other key runs the action it is the shortcut of. Every key
 * but those that mark a run ends the run.
 */
function reduceBrowse(marking: ViewState, inventory: Inventory, key: string): Result {
  const move = RANGE_MOVES[key]
  if (move) {
    return none(extended(marking, inventory, move))
  }
  const view = { ...marking, range: null }
  if (key === 'enter') {
    return none({ ...view, mode: 'menu', menuCursor: 0 })
  }
  if (key === 'left' || key === 'h') {
    return none({ ...view, tab: steppedTab(view, -1) })
  }
  if (key === 'right' || key === 'l') {
    return none({ ...view, tab: steppedTab(view, 1) })
  }
  if (MOVES.has(key)) {
    return none(withCursor(view, movedCursor(cursorOf(view), rowIds(view, inventory).length, key)))
  }
  return dispatch(view, inventory, key)
}

export const closedMenu = (view: ViewState): ViewState => ({ ...view, mode: 'browse', menuCursor: 0 })

/**
 * Moves the menu cursor and runs rows. Any other key a browse shortcut
 * stands for closes the menu and runs as in browse mode; the rest do nothing.
 */
function reduceMenu(view: ViewState, inventory: Inventory, key: string): Result {
  const { items } = menuItems(view, inventory)
  if (key === 'esc') {
    return none(closedMenu(view))
  }
  if (key === 'enter') {
    const item = items[view.menuCursor]
    return item ? runMenuItem(view, inventory, item) : none(closedMenu(view))
  }
  if (MOVES.has(key)) {
    return none({ ...view, menuCursor: movedCursor(view.menuCursor, items.length, key) })
  }
  if (actionFor(view, inventory, key) || TAB_KEYS.has(key)) {
    return reduceBrowse(closedMenu(view), inventory, key)
  }
  return none(view)
}

/** Closes the menu and dispatches the row's key; a filter row that cycles leaves the menu open on it. */
function runMenuItem(view: ViewState, inventory: Inventory, item: MenuItem): Result {
  const closed = closedMenu(view)
  const result = dispatch(item.member >= 0 ? { ...closed, member: item.member } : closed, inventory, item.key)
  if (!item.stays) {
    return result
  }
  const at = menuItems(result.view, inventory).items.findIndex(other => other.key === item.key)
  return { ...result, view: { ...result.view, mode: 'menu', menuCursor: Math.max(0, at) } }
}
