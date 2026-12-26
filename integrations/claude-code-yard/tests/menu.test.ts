import { describe, expect, test } from 'claude-code/testing'

import { ACTIONS, EMPTY_INVENTORY, initialView, menuItems, reconcile, reduceKey } from '../hooks/model'
import type { Inventory, ViewState } from '../types'
import { LIVE, fixture, gradedFixture, keys, packFixture, press, typed } from './fixture'

const down = (count: number) => Array<string>(count).fill('j')

// Every place the menu opens on: each suggestions kind, each live rule, a retired
// rule, a rule with two marks.
const STARTS: [string, string[]][] = [
  ['the conflict', keys('1')],
  ['the duplicate', keys('1 j')],
  ['the observation', keys('1 j j')],
  ['the stale candidate', keys('1 j j j')],
  ...LIVE.map((id, at): [string, string[]] => [`rule ${id}`, [...keys('2'), ...down(at)]]),
  ['a retired rule', keys('2 t t t t')],
  ['a rule with two marks', keys('2 space j space')],
  ['every suggestion marked', keys('1 space shift+end k')],
  ['every live rule marked', keys('2 space shift+end k')],
  ['a retired rule marked', keys('2 t t t t space')],
]

// The places only the pack fixture has: a pack rule, a muted one, a pack.
const PACK_STARTS: [string, string[], Inventory][] = [
  ['a pack rule', keys('2 j j j j j j'), packFixture()],
  ['a muted pack rule', keys('2 t t t t end'), packFixture()],
  ['a pack', keys('3'), packFixture()],
  ['a graded rule', keys('2'), gradedFixture()],
]

const labelsOn = (sequence: string[]) => {
  const inventory = fixture()
  return menuItems(press(inventory, sequence).view, inventory).items.map(item => item.label)
}

describe('the actions menu', () => {
  for (const [name, sequence] of STARTS) {
    test(`each row on ${name} does what its shortcut does`, () => {
      const inventory = fixture()
      const view = press(inventory, sequence).view
      const { items } = menuItems(view, inventory)
      expect(items.length).toBeGreaterThan(0)
      items.forEach((item, at) => {
        const viaMenu = reduceKey({ ...view, mode: 'menu', menuCursor: at }, inventory, 'enter')
        const viaKey = reduceKey(item.member >= 0 ? { ...view, member: item.member } : view, inventory, item.key)
        expect(viaMenu.op).toEqual(viaKey.op)
        if (item.stays) {
          expect(viaMenu.view.mode).toBe('menu')
          expect(menuItems(viaMenu.view, inventory).items[viaMenu.view.menuCursor]?.key).toBe(item.key)
          expect({ ...viaMenu.view, mode: 'browse', menuCursor: 0 }).toEqual(viaKey.view)
        } else {
          expect(viaMenu.view).toEqual(viaKey.view)
        }
      })
    })
  }

  test('every action with a menu label is a row somewhere, and every row shows its shortcut', () => {
    const rowKeys = new Set<string>()
    const starts: [string, string[], Inventory][] = [...STARTS.map(([name, sequence]): [string, string[], Inventory] => [name, sequence, fixture()]), ...PACK_STARTS]
    for (const [, sequence, inventory] of starts) {
      for (const item of menuItems(press(inventory, sequence).view, inventory).items) {
        // A conflict's Keep rows stand for c on each member.
        expect(item.shortcut).toBe(item.member >= 0 ? '' : item.key)
        if (item.member < 0) rowKeys.add(item.key)
      }
    }
    expect([...rowKeys].sort()).toEqual([...new Set(ACTIONS.filter(action => action.menu !== '').map(action => action.key))].sort())
    expect(ACTIONS.filter(action => action.menu === '').map(action => action.key)).toEqual(['c', 'tab', '1', '2', '3'])
  })

  const menus: [string, string[], string[]][] = [
    ['conflict', keys('1'), ['Keep: Directive of r-conf1', 'Keep: Directive of r-conf2', 'Mark', 'Ask Claude', 'Reload', 'Help']],
    ['duplicate', keys('1 j'), ['Merge', 'Keep separate', 'Mark', 'Ask Claude', 'Reload', 'Help']],
    ['pending', keys('1 j j'), ['New rule', 'Ignore', 'Mark', 'Ask Claude', 'Reload', 'Help']],
    ['stale', keys('1 j j j'), ['Accept', 'Retire', 'Mark', 'Ask Claude', 'Reload', 'Help']],
    ['a marked suggestion', keys('1 j space'), ['Keep separate 1 marked', 'Ask Claude 1 marked', 'Clear marks', 'Reload', 'Help']],
    [
      'a candidate rule',
      keys('2'),
      ['Accept', 'Rescope', 'Edit directive', 'Example', 'Surfaces', 'Pin', 'Retire', 'Mark', 'New rule', 'Polish: all scopes', 'Status: live', 'Scope: all', 'Surface: all', 'Search', 'Reload', 'Help'],
    ],
    [
      'a pinned rule',
      keys('2 j j j'),
      ['Rescope', 'Edit directive', 'Example', 'Surfaces', 'Unpin', 'Retire', 'Mark', 'New rule', 'Polish: all scopes', 'Status: live', 'Scope: all', 'Surface: all', 'Search', 'Reload', 'Help'],
    ],
    [
      'a marked rule with another marked',
      keys('2 space j space'),
      ['Accept 2 marked', 'Rescope 2 marked', 'Pin 2 marked', 'Retire 2 marked', 'Merge 2 marked', 'Clear marks', 'New rule', 'Polish: all scopes', 'Status: live', 'Scope: all', 'Surface: all', 'Search', 'Reload', 'Help'],
    ],
    ['a retired rule', keys('2 t t t t'), ['Restore', 'Mark', 'New rule', 'Polish: all scopes', 'Status: retired', 'Scope: all', 'Surface: all', 'Search', 'Reload', 'Help']],
    ['an imported rule', keys('2 j j j j j j'), ['Mark', 'New rule', 'Polish: all scopes', 'Status: live', 'Scope: all', 'Surface: all', 'Search', 'Reload', 'Help']],
    [
      'a filtered rules tab',
      keys('2 o o f f f f f'),
      ['Rescope', 'Edit directive', 'Example', 'Surfaces', 'Pin', 'Retire', 'Mark', 'New rule', 'Polish: milo', 'Status: live', 'Scope: milo', 'Surface: testing', 'Search', 'Reload', 'Help'],
    ],
  ]
  for (const [name, sequence, want] of menus) {
    test(`the rows on ${name}`, () => {
      expect(labelsOn(sequence)).toEqual(want)
    })
  }

  test('the item rows come before the view rows, and an imported rule is read-only', () => {
    const inventory = fixture()
    const conflict = menuItems(press(inventory, keys('1')).view, inventory)
    expect(conflict.viewStart).toBe(4)
    expect(conflict.readOnly).toBe(false)
    const imported = menuItems(press(inventory, keys('2 j j j j j j')).view, inventory)
    expect(imported.viewStart).toBe(1)
    expect(imported.readOnly).toBe(true)
  })

  test('the pane has no Quit, Resolve all or Auto resolve row', () => {
    for (const [, sequence] of STARTS) {
      for (const label of labelsOn(sequence)) {
        expect(['Quit', 'Resolve all', 'Auto resolve']).not.toContain(label)
      }
    }
  })

  test('an empty list offers reload and help', () => {
    const view = reduceKey(initialView(), EMPTY_INVENTORY, 'enter').view
    expect(view.mode).toBe('menu')
    expect(menuItems(view, EMPTY_INVENTORY).items.map(item => item.label)).toEqual(['Reload', 'Help'])
  })

  type Case = { name: string; keys: string[]; mode: ViewState['mode']; op?: unknown; check?: (view: ViewState) => void }
  const cases: Case[] = [
    { name: 'enter opens it on the first row', keys: keys('1 enter'), mode: 'menu', check: view => expect(view.menuCursor).toBe(0) },
    { name: 'esc closes it', keys: keys('1 enter esc'), mode: 'browse' },
    { name: 'the second Keep row keeps the second rule', keys: keys('1 enter j enter'), mode: 'browse', op: { type: 'resolve', id: 'r-conf2' } },
    { name: 'Merge opens the merge form', keys: keys('1 j enter enter'), mode: 'mergeRetain' },
    { name: 'Ask Claude asks', keys: keys('1 j enter j j j enter'), mode: 'browse', op: { type: 'ask', keys: ['duplicate:1'] } },
    { name: 'Mark marks', keys: keys('1 j enter j j enter'), mode: 'browse', check: view => expect(view.marks.suggestions).toEqual(['duplicate:1']) },
    { name: 'Clear marks clears them', keys: keys('1 j space enter j j enter'), mode: 'browse', check: view => expect(view.marks.suggestions).toEqual([]) },
    { name: 'the cursor stops at the last row', keys: [...keys('1 j enter'), ...down(20)], mode: 'menu', check: view => expect(view.menuCursor).toBe(5) },
    { name: 'end then up', keys: keys('1 j enter end up'), mode: 'menu', check: view => expect(view.menuCursor).toBe(4) },
    {
      name: 'a filter row cycles and keeps the menu open on it',
      keys: [...keys('2 enter'), ...down(10), 'enter', 'enter'],
      mode: 'menu',
      check: view => {
        expect(view.statusFilter).toBe('active')
        expect(view.menuCursor).toBe(9)
      },
    },
    { name: 'a shortcut runs with the menu open and closes it', keys: keys('2 enter a'), mode: 'browse', op: { type: 'accept', id: 'r-cand' } },
    { name: 'a shortcut that opens a form', keys: keys('2 enter e'), mode: 'editDirective' },
    { name: 'a key that is no shortcut does nothing', keys: keys('2 enter w'), mode: 'menu' },
    { name: 'left closes it and goes to Suggestions', keys: keys('2 enter left'), mode: 'browse', check: view => expect(view.tab).toBe('suggestions') },
    { name: 'l closes it and goes to the Rules tab', keys: keys('1 enter l'), mode: 'browse', check: view => expect(view.tab).toBe('rules') },
    { name: 'Help opens help', keys: [...keys('1 enter'), ...down(6), 'enter'], mode: 'help' },
    { name: 'Reload reloads', keys: keys('1 j enter end k enter'), mode: 'browse', op: { type: 'reload' } },
  ]
  for (const one of cases) {
    test(one.name, () => {
      const { view, op } = press(fixture(), one.keys)
      expect(view.mode).toBe(one.mode)
      expect(op).toEqual(one.op ?? null)
      one.check?.(view)
    })
  }

  test('a reload keeps the menu open and its cursor on a row', () => {
    const inventory = fixture()
    const { view } = press(inventory, keys('1 enter end'))
    const emptied = { ...inventory, suggestions: [] }
    const after = reconcile(view, emptied)
    expect(after.mode).toBe('menu')
    expect(after.menuCursor).toBe(1)
    expect(menuItems(after, emptied).items[after.menuCursor]?.label).toBe('Help')
  })
})

describe('the Yes/No chooser', () => {
  const cases: [string, string[], unknown, string][] = [
    ['enter on the first answer declines', keys('2 j j x enter'), null, 'Rule not retired.'],
    ['up then enter retires', keys('2 j j x up enter'), { type: 'retire', id: 'r-active' }, ''],
    ['k then enter retires', keys('2 j j x k enter'), { type: 'retire', id: 'r-active' }, ''],
    ['down stays on No', keys('2 j j x down enter'), null, 'Rule not retired.'],
    ['y retires', keys('2 j j x y'), { type: 'retire', id: 'r-active' }, ''],
    ['n declines', keys('2 j j x up n'), null, 'Rule not retired.'],
    ['a merge declines on enter', keys('2 space j space m enter enter enter enter'), null, 'Rules not merged.'],
    ['a merge confirms with up and enter', keys('2 space j space m enter enter enter up enter'), { type: 'merge', into: 'r-cand', from: ['r-dormant'] }, ''],
    ['a new rule declines on enter', keys('1 j j n enter enter enter enter'), null, 'Rule not created.'],
  ]
  for (const [name, sequence, op, message] of cases) {
    test(name, () => {
      const result = press(fixture(), sequence)
      expect(result.op).toEqual(op)
      expect(result.view.mode).toBe('browse')
      expect(result.view.message).toBe(message)
    })
  }

  test('the chooser opens on No', () => {
    const { view } = press(fixture(), keys('2 j j x'))
    expect(view.mode).toBe('confirm')
    expect(view.form?.choice).toBe(1)
  })
})

describe('arrows and h, l', () => {
  const cases: [string, string[], ViewState['tab']][] = [
    ['right goes to the Rules tab', keys('right'), 'rules'],
    ['l goes to the Rules tab', keys('l'), 'rules'],
    ['right goes to the Packs tab', keys('2 right'), 'packs'],
    ['right on the Packs tab stays', keys('3 right'), 'packs'],
    ['left goes to Suggestions', keys('2 left'), 'suggestions'],
    ['h goes to Suggestions', keys('2 h'), 'suggestions'],
    ['left on Suggestions stays', keys('left'), 'suggestions'],
  ]
  for (const [name, sequence, tab] of cases) {
    test(name, () => {
      const { view, op } = press(fixture(), sequence)
      expect(view.tab).toBe(tab)
      expect(view.mode).toBe('browse')
      expect(op).toBeNull()
      expect(view.message).toBe('')
    })
  }

  test('h and l type into a text field, left and right do nothing there', () => {
    const typedIn = press(fixture(), [...keys('2 e'), ...typed('hl')]).view
    expect(typedIn.mode).toBe('editDirective')
    expect(typedIn.draft).toBe('Directive of r-candhl')
    const arrows = press(fixture(), keys('2 e left right')).view
    expect(arrows.mode).toBe('editDirective')
    expect(arrows.draft).toBe('Directive of r-cand')
    expect(arrows.tab).toBe('rules')
  })

  test('left and right leave a chooser as it is', () => {
    const before = press(fixture(), keys('2 g j')).view
    const after = press(fixture(), keys('left right h l'), before).view
    expect(after).toEqual(before)
  })
})
