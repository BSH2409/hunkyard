import { describe, expect, test } from 'claude-code/testing'

import { clicked, frameOf, menuItems, reduceKey, scrolled, visibleRules } from '../hooks/model'
import type { Inventory, Region, ViewState } from '../types'
import { fixture, keys, press, typed } from './fixture'

const SIZES: [number, number][] = [
  [40, 20],
  [48, 30],
  [60, 40],
]

const VIEWS: [string, string[]][] = [
  ['the conflict', []],
  ['the duplicate', keys('j')],
  ['the rules', keys('2 j')],
  ['the rules with a search', [...keys('2 t /'), ...typed('d'), 'enter']],
  ['the conflict menu', keys('enter')],
  ['a rule menu', keys('2 enter j')],
  ['an imported rule menu', keys('2 j j j j j j enter')],
  ['a rescope', keys('2 g')],
  ['a surfaces checklist', keys('2 s j')],
  ['a merge keep chooser', keys('2 space j space m')],
  ['a retire chooser', keys('2 x')],
  ['an edit', keys('2 e')],
  ['help', keys('?')],
]

const middle = (region: Region) => Math.floor((region.from + region.to - 1) / 2)

const cut = (text: string, region: Region) => [...text].slice(region.from, region.to).join('')

const cursorOf = (view: ViewState) => (view.tab === 'suggestions' ? view.suggestionCursor : view.ruleCursor)

const visibleIds = (view: ViewState, inventory: Inventory) =>
  view.tab === 'suggestions' ? inventory.suggestions.map(suggestion => suggestion.key) : visibleRules(inventory, view).map(rule => rule.id)

/** What the text a region covers must show for the click it claims. */
function claims(view: ViewState, inventory: Inventory, region: Region): string {
  const { click } = region
  switch (click.kind) {
    case 'key':
      return { '1': 'Suggestions', '2': 'Rules', '3': 'Packs', y: 'Yes', n: 'No', t: 'status ', o: 'scope ', f: 'surface ', b: 'pack ', L: 'layer ', '/': '"' }[click.key] ?? `key ${click.key}`
    case 'header':
      return '── '
    case 'row':
      // A row is a click on the cursor column and on the item, which names it.
      if (region.from === 0) return ''
      return view.tab === 'suggestions' ? ['CONFLICT', 'DUPLICATE', 'PENDING', 'STALE'][click.index]! : visibleRules(inventory, view)[click.index]!.status
    case 'mark':
      return ''
    case 'member':
      return ''
    case 'menu':
      return [...menuItems(view, inventory).items[click.index]!.label].slice(0, 6).join('')
    case 'choice': {
      const form = view.form!
      if (view.mode === 'mergeRetain') return 'Directive of ' + form.members[click.index]
      if (view.mode === 'rescope') return ['global', 'milo', 'orion'][click.index]!
      return form.options[click.index]!
    }
  }
}

/** Checks the click on region did what its kind says. */
function checkEffect(view: ViewState, inventory: Inventory, region: Region, columns: number, rows: number) {
  const result = clicked(view, inventory, middle(region), region.row, columns, rows)
  const { click } = region
  switch (click.kind) {
    case 'key':
      expect(result).toEqual(reduceKey(view, inventory, click.key))
      return
    case 'header':
      expect(result).toEqual({ view, op: null })
      return
    case 'mark':
      expect(cursorOf(result.view)).toBe(cursorOf(view))
      expect(result.view.marks[view.tab]).toEqual([visibleIds(view, inventory)[click.index]!])
      expect(result.op).toBeNull()
      return
    case 'row':
      expect(cursorOf(result.view)).toBe(click.index)
      expect(result.view.mode).toBe(click.index === cursorOf(view) ? 'menu' : 'browse')
      expect(result.op).toBeNull()
      return
    case 'member':
      expect(result.view).toEqual({ ...view, member: click.index, message: '' })
      return
    case 'menu':
      expect(result).toEqual(reduceKey({ ...view, menuCursor: click.index }, inventory, 'enter'))
      return
    case 'choice': {
      const form = view.form!
      if (view.mode === 'surfaces') {
        const option = form.options[click.index]!
        expect(result.view.form?.checked.includes(option)).toBe(!form.checked.includes(option))
        expect(result.view.form?.choice).toBe(click.index)
      } else if (click.index === form.choice) {
        expect(result).toEqual(reduceKey(view, inventory, 'enter'))
      } else {
        expect(result.view.form?.choice).toBe(click.index)
        expect(result.view.mode).toBe(view.mode)
      }
      expect(result.view.mode === 'browse' && result.op === null).toBe(false)
    }
  }
}

describe('regions', () => {
  for (const [columns, rows] of SIZES) {
    for (const [name, sequence] of VIEWS) {
      test(`${name} at ${columns}x${rows}: each region is where its text is and does what it says`, () => {
        const inventory = fixture()
        const view = press(inventory, sequence).view
        const frame = frameOf(view, inventory, columns, rows)
        for (const region of frame.regions) {
          expect(region.row).toBeGreaterThanOrEqual(0)
          expect(region.row).toBeLessThan(frame.lines.length)
          expect(region.from).toBeGreaterThanOrEqual(0)
          expect(region.to).toBeGreaterThan(region.from)
          expect(region.to).toBeLessThanOrEqual(Math.min(columns, [...frame.lines[region.row]!.text].length))
          expect(cut(frame.lines[region.row]!.text, region)).toContain(claims(view, inventory, region))
          checkEffect(view, inventory, region, columns, rows)
        }
      })

      test(`${name} at ${columns}x${rows}: a click on a line without a region does nothing`, () => {
        const inventory = fixture()
        const view = press(inventory, sequence).view
        const frame = frameOf(view, inventory, columns, rows)
        frame.lines.forEach((_, row) => {
          if (frame.regions.some(region => region.row === row)) return
          for (const x of [0, Math.floor(columns / 2), columns - 1]) {
            const result = clicked(view, inventory, x, row, columns, rows)
            if (view.mode === 'help') expect(result.view.mode).toBe('browse')
            else expect(result).toEqual({ view, op: null })
          }
        })
      })
    }
  }

  const expectKinds: [string, string[], Region['click']['kind'][]][] = [
    ['browse on a conflict', [], ['key', 'mark', 'row', 'member']],
    ['the rules', keys('2'), ['header', 'key', 'mark', 'row']],
    ['the menu', keys('j enter'), ['key', 'mark', 'row', 'menu']],
    ['a chooser', keys('2 g'), ['choice']],
    ['a checklist', keys('2 s'), ['choice']],
    ['the Yes/No chooser', keys('2 x'), ['key']],
    ['a text form', keys('2 e'), []],
    ['help', keys('?'), []],
  ]
  for (const [name, sequence, kinds] of expectKinds) {
    test(`${name} has regions of kind ${kinds.join(', ') || 'none'}`, () => {
      const inventory = fixture()
      const frame = frameOf(press(inventory, sequence).view, inventory, 48, 30)
      expect([...new Set(frame.regions.map(region => region.click.kind))].sort()).toEqual([...kinds].sort())
    })
  }

  test('the tabs, a conflict member and the answers by their clicks', () => {
    const inventory = fixture()
    const frame = frameOf(initialConflict(inventory), inventory, 48, 30)
    expect(frame.regions.filter(region => region.click.kind === 'key').map(region => cut(frame.lines[region.row]!.text, region))).toEqual(['[Suggestions 4]', ' Rules 9 ', ' Packs 0'])
    const second = frame.regions.filter(region => region.click.kind === 'member' && region.click.index === 1)
    expect(second.map(region => frame.lines[region.row]!.text.trim())).toEqual(['Directive of r-conf2', 'global · conflicted · seen 1× in 1 session'])
    const chooser = frameOf(press(inventory, keys('2 x')).view, inventory, 48, 30)
    expect(chooser.regions.map(region => region.click)).toEqual([
      { kind: 'key', key: 'y' },
      { kind: 'key', key: 'n' },
    ])
  })
})

const initialConflict = (inventory: Inventory) => press(inventory, []).view

describe('clicks', () => {
  const rowAt = (view: ViewState, inventory: Inventory, index: number) =>
    frameOf(view, inventory, 48, 30).regions.find(region => region.click.kind === 'row' && region.click.index === index)!

  test('a click on a row selects it, and a second click opens the menu', () => {
    const inventory = fixture()
    let view = press(inventory, []).view
    const row = rowAt(view, inventory, 2)
    view = clicked(view, inventory, 10, row.row, 48, 30).view
    expect(view.suggestionCursor).toBe(2)
    expect(view.mode).toBe('browse')
    view = clicked(view, inventory, 10, row.row, 48, 30).view
    expect(view.mode).toBe('menu')
    expect(view.menuCursor).toBe(0)
  })

  test('a click on another row closes the menu and selects it', () => {
    const inventory = fixture()
    const view = press(inventory, keys('enter')).view
    const after = clicked(view, inventory, 10, rowAt(view, inventory, 1).row, 48, 30).view
    expect(after.mode).toBe('browse')
    expect(after.suggestionCursor).toBe(1)
  })

  test('a click on a menu row runs it', () => {
    const inventory = fixture()
    const view = press(inventory, keys('enter')).view
    const keep = frameOf(view, inventory, 48, 30).regions.find(region => region.click.kind === 'menu' && region.click.index === 1)!
    expect(clicked(view, inventory, 5, keep.row, 48, 30).op).toEqual({ type: 'resolve', id: 'r-conf2' })
  })

  test('a click on Yes retires, on No declines', () => {
    const inventory = fixture()
    const view = press(inventory, keys('2 j j x')).view
    const answers = frameOf(view, inventory, 48, 30).regions
    expect(clicked(view, inventory, 3, answers[0]!.row, 48, 30).op).toEqual({ type: 'retire', id: 'r-active' })
    const declined = clicked(view, inventory, 3, answers[1]!.row, 48, 30)
    expect(declined.op).toBeNull()
    expect(declined.view.message).toBe('Rule not retired.')
  })

  test('a click outside an open text form keeps the form and its draft', () => {
    const inventory = fixture()
    const view = press(inventory, [...keys('2 e'), ...typed(' more')]).view
    for (let row = 0; row < 30; row += 1) {
      for (const x of [0, 5, 20, 47]) {
        expect(clicked(view, inventory, x, row, 48, 30)).toEqual({ view, op: null })
      }
    }
  })

  test('a click outside the pane does nothing', () => {
    const inventory = fixture()
    const view = press(inventory, []).view
    for (const [x, y] of [
      [-1, 1],
      [48, 1],
      [5, 30],
      [5, -1],
    ] as const) {
      expect(clicked(view, inventory, x, y, 48, 30)).toEqual({ view, op: null })
    }
  })

  test('any click closes help', () => {
    const inventory = fixture()
    const view = press(inventory, keys('2 ?')).view
    const after = clicked(view, inventory, 0, 29, 48, 30).view
    expect(after.mode).toBe('browse')
    expect(after.tab).toBe('rules')
  })
})

describe('the wheel', () => {
  const listRow = (view: ViewState, inventory: Inventory) => frameOf(view, inventory, 48, 30).regions.find(region => region.click.kind === 'row')!

  const cases: [string, string[], number, number][] = [
    ['a notch down moves 3', keys('2'), 1, 3],
    ['two notches down move 6', keys('2'), 2, 6],
    ['it stops at the last rule', keys('2 j j j j'), 5, 8],
    ['a notch up moves 3 back', keys('2 end'), -1, 5],
    ['it stops at the first rule', keys('2 j'), -1, 0],
  ]
  for (const [name, sequence, delta, cursor] of cases) {
    test(name, () => {
      const inventory = fixture()
      const view = press(inventory, sequence).view
      const result = scrolled(view, inventory, 5, listRow(view, inventory).row, delta, 48, 30)
      expect(result.view.ruleCursor).toBe(cursor)
      expect(result.op).toBeNull()
    })
  }

  test('the wheel moves the suggestions selection and resets the member', () => {
    const inventory = fixture()
    const view = press(inventory, keys('tab')).view
    const after = scrolled(view, inventory, 5, listRow(view, inventory).row, 1, 48, 30).view
    expect(after.suggestionCursor).toBe(3)
    expect(after.member).toBe(0)
  })

  test('the wheel over the detail, the header or a form does nothing', () => {
    const inventory = fixture()
    for (const sequence of [keys('j'), keys('2 g'), keys('2 e')]) {
      const view = press(inventory, sequence).view
      const listRows = new Set(frameOf(view, inventory, 48, 30).regions.filter(region => region.click.kind === 'row').map(region => region.row))
      for (let row = 0; row < 30; row += 1) {
        if (listRows.has(row)) continue
        expect(scrolled(view, inventory, 5, row, 1, 48, 30)).toEqual({ view, op: null })
      }
    }
  })
})
