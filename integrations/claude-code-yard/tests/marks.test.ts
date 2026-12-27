import { describe, expect, test } from 'claude-code/testing'

import { EMPTY_INVENTORY, clicked, escapeButtonOf, frameOf, linesOf, reconcile, scrolled } from '../hooks/model'
import type { Inventory, ViewState } from '../types'
import { SURFACES, fixture, keys, press, rule, shown } from './fixture'

/** 25 global rules, r-00 to r-24. */
const paged = (): Inventory => ({
  ...EMPTY_INVENTORY,
  rules: Array.from({ length: 25 }, (_, at) => rule(`r-${String(at).padStart(2, '0')}`, 'active', 'global', '', ['naming'])),
  surfaces: SURFACES,
})

const ruleRange = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, at) => `r-${String(from + at).padStart(2, '0')}`)

const marksOf = (view: ViewState) => view.marks[view.tab]

const cursorOf = (view: ViewState) => (view.tab === 'rules' ? view.ruleCursor : view.suggestionCursor)

describe('marking rows', () => {
  const cases: { name: string; inventory?: Inventory; keys: string[]; marks: string[]; cursor: number }[] = [
    { name: 'shift+down marks the row left and the row arrived at', keys: keys('1 shift+down'), marks: ['conflict:1', 'duplicate:1'], cursor: 1 },
    { name: 'holding shift marks a run', keys: keys('1 shift+down shift+down'), marks: ['conflict:1', 'duplicate:1', 'observation:1'], cursor: 2 },
    { name: 'shift+up marks upwards', keys: keys('1 end shift+up shift+up'), marks: ['duplicate:1', 'observation:1', 'stale_candidate:1'], cursor: 1 },
    { name: 'moving back shrinks the run', keys: keys('1 shift+down shift+down shift+up'), marks: ['conflict:1', 'duplicate:1'], cursor: 1 },
    { name: 'moving back to the anchor keeps only it', keys: keys('1 shift+down shift+down shift+up shift+up'), marks: ['conflict:1'], cursor: 0 },
    { name: 'moving past the anchor turns the run round', keys: keys('1 j shift+down shift+up shift+up'), marks: ['conflict:1', 'duplicate:1'], cursor: 0 },
    { name: 'J and K mark as shifted arrows do', keys: keys('1 J J K'), marks: ['conflict:1', 'duplicate:1'], cursor: 1 },
    {
      name: 'plain movement drops the anchor and keeps the marks',
      keys: keys('1 shift+down j shift+down'),
      marks: ['conflict:1', 'duplicate:1', 'observation:1', 'stale_candidate:1'],
      cursor: 3,
    },
    { name: 'a new run shrinks back to its own anchor', keys: keys('1 shift+down j shift+down shift+up'), marks: ['conflict:1', 'duplicate:1', 'observation:1'], cursor: 2 },
    { name: 'a run passing back keeps a mark made with space', keys: keys('1 j j space k k shift+down shift+up'), marks: ['conflict:1', 'observation:1'], cursor: 0 },
    { name: 'space ends a run', keys: keys('1 shift+down shift+down space shift+up'), marks: ['conflict:1', 'duplicate:1', 'observation:1'], cursor: 1 },
    { name: 'a run stops at the last row', keys: keys('1 end shift+down'), marks: ['stale_candidate:1'], cursor: 3 },
    { name: 'rules: a run crosses group headers', keys: keys('2 end k k shift+down shift+down'), marks: ['r-dup1', 'r-dup2', 'r-imported'], cursor: 8 },
    { name: 'rules: shift+pgdn marks a page', inventory: paged(), keys: keys('2 shift+pgdn'), marks: ruleRange(0, 10), cursor: 10 },
    { name: 'rules: shift+pgup takes the page back', inventory: paged(), keys: keys('2 shift+pgdn shift+pgup'), marks: ruleRange(0, 0), cursor: 0 },
    { name: 'rules: shift+end marks to the last', inventory: paged(), keys: keys('2 j j shift+end'), marks: ruleRange(2, 24), cursor: 24 },
    { name: 'rules: shift+home marks to the first', inventory: paged(), keys: keys('2 end shift+home'), marks: ruleRange(0, 24), cursor: 0 },
    { name: 'space marks the selected item', keys: keys('1 j space'), marks: ['duplicate:1'], cursor: 1 },
    { name: 'space again unmarks it', keys: keys('1 j space space'), marks: [], cursor: 1 },
    { name: 'space marks a rule', keys: keys('2 j space'), marks: ['r-dormant'], cursor: 1 },
    { name: 'space marks an imported rule', keys: keys('2 j j j j j j space'), marks: ['r-imported'], cursor: 6 },
    { name: 'space marks a retired rule', keys: keys('2 t t t t space'), marks: ['r-retired'], cursor: 0 },
    { name: 'esc clears the marks', keys: keys('1 space J esc'), marks: [], cursor: 1 },
    { name: "esc clears the rules' marks", keys: keys('2 space J esc'), marks: [], cursor: 1 },
    { name: 'marks belong to their tab', keys: keys('1 space J 2'), marks: [], cursor: 0 },
  ]
  for (const tc of cases) {
    test(tc.name, () => {
      const { view, op } = press(tc.inventory ?? fixture(), tc.keys)
      expect(op).toBeNull()
      expect(marksOf(view)).toEqual(tc.marks)
      expect(cursorOf(view)).toBe(tc.cursor)
    })
  }

  test('a run on an empty list marks nothing', () => {
    expect(press(EMPTY_INVENTORY, keys('1 shift+down J')).view.marks).toEqual({ suggestions: [], rules: [], packs: [] })
  })

  test('esc clears only the current tab, and without marks it does nothing', () => {
    const { view } = press(fixture(), keys('1 space 2 space esc 1'))
    expect(view.marks).toEqual({ suggestions: ['conflict:1'], rules: [], packs: [] })
    expect(press(fixture(), keys('esc esc'), view).view.message).toBe('ctrl+g does nothing here; press ? for help.')
  })

  test('a reload keeps the marks of items that still exist and ends the run', () => {
    const inventory = fixture()
    const { view } = press(inventory, keys('1 space end space 2 space end k space shift+down'))
    expect(view.range).not.toBeNull()
    const reloaded: Inventory = {
      ...inventory,
      suggestions: inventory.suggestions.filter(one => one.key !== 'conflict:1'),
      rules: inventory.rules.filter(one => one.id !== 'r-dup1'),
    }
    const after = reconcile(view, reloaded)
    expect(after.marks).toEqual({ suggestions: ['stale_candidate:1'], rules: ['r-cand', 'r-dup2'], packs: [] })
    expect(after.range).toBeNull()
  })
})

describe('the marker column', () => {
  for (const columns of [40, 48, 60]) {
    for (const [tab, index, id] of [
      ['1', 2, 'observation:1'],
      ['2', 1, 'r-dormant'],
    ] as const) {
      test(`tab ${tab} at ${columns} columns: a click on it marks and unmarks the row and keeps the cursor`, () => {
        const inventory = fixture()
        const view = press(inventory, keys(tab)).view
        const marker = frameOf(view, inventory, columns, 30).regions.find(region => region.click.kind === 'mark' && region.click.index === index)!
        expect([marker.from, marker.to]).toEqual([2, 4])
        const marked = clicked(view, inventory, marker.from, marker.row, columns, 30)
        expect(marked.op).toBeNull()
        expect(marksOf(marked.view)).toEqual([id])
        expect(cursorOf(marked.view)).toBe(cursorOf(view))
        expect([...frameOf(marked.view, inventory, columns, 30).lines[marker.row]!.text].slice(2, 4).join('')).toBe('* ')
        expect(marksOf(clicked(marked.view, inventory, marker.from + 1, marker.row, columns, 30).view)).toEqual([])
      })
    }
  }

  test('a click on a row or the wheel ends a run and keeps its marks', () => {
    const inventory = fixture()
    const view = press(inventory, keys('2 shift+down')).view
    const row = frameOf(view, inventory, 48, 30).regions.find(region => region.click.kind === 'row' && region.click.index === 4)!
    const byClick = clicked(view, inventory, 10, row.row, 48, 30).view
    const byWheel = scrolled(view, inventory, 10, row.row, 1, 48, 30).view
    for (const after of [byClick, byWheel]) {
      expect(after.range).toBeNull()
      expect(marksOf(after)).toEqual(['r-cand', 'r-dormant'])
    }
  })
})

describe('the pane with marks', () => {
  const views: { name: string; keys: string[]; rows: string[]; itemKeys: string }[] = [
    {
      name: 'the suggestions',
      keys: keys('1 space J'),
      rows: ['  * CONFLICT', '❯ * DUPLICATE', '    PENDING'],
      itemKeys: 'd keep separate  A ask Claude  enter actions  space unmark  ctrl+g clear marks',
    },
    {
      name: 'the rules',
      keys: keys('2 space J J'),
      rows: ['  * candidate', '❯ * active', '    core'],
      itemKeys: 'a accept  g rescope  p pin  x retire  m merge  enter actions  space unmark  ctrl+g clear marks',
    },
  ]
  for (const one of views) {
    for (const columns of [40, 48, 60]) {
      test(`${one.name} at ${columns} columns counts and shows the marks, and the keys that act on them first`, () => {
        const inventory = fixture()
        const view = press(inventory, one.keys).view
        const lines = linesOf(view, inventory, columns, 30)
        expect(lines).toHaveLength(30)
        for (const line of lines) expect([...line.text].length).toBeLessThanOrEqual(columns)
        for (const row of one.rows) expect(lines.some(line => line.text.startsWith(row))).toBe(true)
        expect(lines.find(line => /^─+ \d+ marked/.test(line.text))?.text).toMatch(new RegExp(`^─+ ${marksOf(view).length} marked ─$`))
        // The item keys wrap at the width; joined, they read in order.
        expect(shown(lines).replace(/\n /g, '  ')).toContain(one.itemKeys)
      })
    }
  }

  test('the escape button clears the marks while nothing else is open', () => {
    const inventory = fixture()
    expect(escapeButtonOf(press(inventory, []).view)).toBeNull()
    expect(escapeButtonOf(press(inventory, keys('space')).view)).toBe('clear marks')
    expect(escapeButtonOf(press(inventory, keys('space enter')).view)).toBe('close')
    expect(escapeButtonOf(press(inventory, keys('2 space x')).view)).toBe('cancel')
    expect(escapeButtonOf(press(inventory, keys('2 space a')).view)).toBe('stop')
  })

  test('help lists the keys that mark and those that act on marks', () => {
    const text = shown(linesOf(press(fixture(), keys('?')).view, fixture(), 60, 60))
    for (const want of [
      'Select',
      'space mark',
      'shift+↑↓ J K mark a run',
      'shift+pgup pgdn mark a page',
      'shift+home end mark to the first or last',
      'ctrl+g clear marks',
      'Marked',
      'd keep separate',
      'i ignore',
      'a accept',
      'g rescope',
      'p pin',
      'x retire',
      'u restore',
      'm merge',
      'A ask Claude',
    ]) {
      expect(text).toContain(want)
    }
  })
})
