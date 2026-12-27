// Mirrors internal/yardtui/frame.go.

import type { Inventory, Region, ViewState } from '../types'
import { type Result, none } from './forms'
import { closedMenu, reduceKey } from './keys'
import { frameOf } from './lines'
import { cursorOf, rowIds, toggledMark, withCursor } from './marks'
import { clamped } from './selection'

const WHEEL_STEP = 3

function regionAt(view: ViewState, inventory: Inventory, x: number, y: number, columns: number, rows: number): Region | undefined {
  return frameOf(view, inventory, columns, rows).regions.find(region => region.row === y && region.from <= x && x < region.to)
}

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
      const browsing = closedMenu({ ...cleared, range: null })
      if (click.index === cursorOf(view)) {
        return reduceKey(browsing, inventory, 'enter')
      }
      return none(withCursor(browsing, click.index))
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

export function scrolled(view: ViewState, inventory: Inventory, x: number, y: number, delta: number, columns: number, rows: number): Result {
  const kind = regionAt(view, inventory, x, y, columns, rows)?.click.kind
  if (view.batch || (kind !== 'row' && kind !== 'header' && kind !== 'mark')) {
    return none(view)
  }
  const browsing = closedMenu({ ...view, message: '', range: null })
  return none(withCursor(browsing, clamped(cursorOf(view) + WHEEL_STEP * delta, rowIds(view, inventory).length)))
}
