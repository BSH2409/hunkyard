// Clicks and the wheel, hit-tested against the regions frameOf laid out
// with the lines, so a click lands where its text is drawn. A click does
// what a key does and nothing else. Mirrors internal/yardtui/frame.go.

import type { Inventory, Region, ViewState } from '../types'
import { type Result, none } from './forms'
import { closedMenu, reduceKey } from './keys'
import { frameOf } from './lines'
import { toggledMark } from './marks'
import { clamped, visibleRules } from './selection'

/** How many rows one notch of the wheel moves the selection. */
const WHEEL_STEP = 3

function regionAt(view: ViewState, inventory: Inventory, x: number, y: number, columns: number, rows: number): Region | undefined {
  return frameOf(view, inventory, columns, rows).regions.find(region => region.row === y && region.from <= x && x < region.to)
}

/**
 * A press of the primary button on cell x, y of the pane drawn at columns
 * by rows. Any click closes help; a click on nothing does nothing, so an
 * open form and its draft stay as they are. While a batch runs, no click
 * does anything.
 */
export function clicked(view: ViewState, inventory: Inventory, x: number, y: number, columns: number, rows: number): Result {
  if (view.batch) {
    return none(view)
  }
  if (view.mode === 'help') {
    return none({ ...view, mode: 'browse', message: '' })
  }
  const target = regionAt(view, inventory, x, y, columns, rows)
  if (!target) {
    return none(view)
  }
  const { click } = target
  const cleared = { ...view, message: '' }
  switch (click.kind) {
    case 'key':
      return reduceKey(cleared, inventory, click.key)
    case 'row': {
      // A click on the selected row opens the menu; on another row, selects it.
      const browsing = closedMenu({ ...cleared, range: null })
      if (click.index === (view.tab === 'rules' ? view.ruleCursor : view.inboxCursor)) {
        return reduceKey(browsing, inventory, 'enter')
      }
      return none(view.tab === 'rules' ? { ...browsing, ruleCursor: click.index } : { ...browsing, inboxCursor: click.index, member: 0 })
    }
    case 'header':
      return none(view)
    case 'mark':
      return none(toggledMark(closedMenu(cleared), inventory, click.index))
    case 'member':
      return none({ ...cleared, member: click.index })
    case 'menu':
      return reduceKey({ ...cleared, menuCursor: click.index }, inventory, 'enter')
    case 'choice': {
      // A checklist row toggles; a chooser row is selected, and chosen when it already was.
      const form = cleared.form!
      if (view.mode === 'surfaces' || view.mode === 'newRuleSurfaces') {
        return reduceKey({ ...cleared, form: { ...form, choice: click.index } }, inventory, ' ')
      }
      if (click.index === form.choice) {
        return reduceKey(cleared, inventory, 'enter')
      }
      return none({ ...cleared, form: { ...form, choice: click.index } })
    }
  }
}

/**
 * delta notches of the wheel (negative is up) on cell x, y of the pane
 * drawn at columns by rows: over the list, its group headers and marker
 * column included, it moves the selection WHEEL_STEP rules a notch;
 * elsewhere, and while a batch runs, it does nothing.
 */
export function scrolled(view: ViewState, inventory: Inventory, x: number, y: number, delta: number, columns: number, rows: number): Result {
  const kind = regionAt(view, inventory, x, y, columns, rows)?.click.kind
  if (view.batch || (kind !== 'row' && kind !== 'header' && kind !== 'mark')) {
    return none(view)
  }
  const browsing = closedMenu({ ...view, message: '', range: null })
  if (view.tab === 'rules') {
    return none({ ...browsing, ruleCursor: clamped(view.ruleCursor + WHEEL_STEP * delta, visibleRules(inventory, view).length) })
  }
  return none({ ...browsing, inboxCursor: clamped(view.inboxCursor + WHEEL_STEP * delta, inventory.suggestions.length), member: 0 })
}
