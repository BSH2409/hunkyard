import { describe, expect, test } from 'claude-code/testing'

import { thousands } from '../hooks/lines'
import { argvOf, clicked, frameOf, initialView, linesOf, menuItems, parseInventory, reconcile, reduceKey, visibleRules } from '../hooks/model'
import type { Op } from '../types'
import { fixture, keys, packFixture, press, shown } from './fixture'

const draw = (sequence: string[], columns: number, rows: number) => {
  const inventory = packFixture()
  return linesOf(press(inventory, sequence).view, inventory, columns, rows)
}

describe('the Packs tab', () => {
  test('the packs are a table under a heading: state, name, rules, muted, last week, version and reach', () => {
    const lines = draw(keys('3'), 100, 30)
    const text = shown(lines)
    expect(text).toContain(' Yard   Suggestions 4   Rules 9  [Packs 3]')
    const table = lines.map(line => line.text.trimEnd())
    const at = table.findIndex(line => line.includes('pack') && line.includes('tokens'))
    expect(table.slice(at, at + 4)).toEqual([
      '         pack                    rules  muted  sent  tokens  version  reach',
      '❯   on   🧱 Backend                  1      1     3      45  v1.2.0   everywhere',
      '    off  shared-tidy                 0      0     0       0  v0.3.0   /work',
      '    on   repo-milo-0123456789ab      2      0     0       0           everywhere',
    ])
    expect(lines[at]!.tone).toBe('dim')
    const off = lines[at + 2]!.spans!
    expect(off.filter(span => span.dim).map(span => span.text.trim())).toEqual(['off', 'shared-tidy', '0      0     0       0  v0.3.0   /work'])
    const noMutes = packFixture()
    noMutes.packs[0]!.muted = 0
    expect(shown(linesOf(press(noMutes, keys('3')).view, noMutes, 100, 30))).not.toContain('muted')
  })

  test('token counts read in thousands from 100, without the decimal from 10k', () => {
    const cases: [number, string][] = [[0, '0'], [37, '37'], [99, '99'], [100, '0.1k'], [317, '0.3k'], [5385, '5.4k'], [9949, '9.9k'], [9950, '10k'], [24650, '25k'], [29762, '30k']]
    for (const [count, want] of cases) expect(thousands(count)).toBe(want)
  })

  test("the selected pack's detail and keys", () => {
    const text = shown(draw(keys('3'), 60, 40))
    for (const want of ['source    https://example.test/packs.git', 'state     on', 'rules     1 rule · 1 muted', 'reach     everywhere', 'hidden    1 rule by personal rules', 'sent      3 rules to sessions in 7 days · 45 tokens', 'd disable']) {
      expect(text).toContain(want)
    }
    expect(shown(draw(keys('3 j'), 60, 40))).toContain('d enable')
  })

  test('without packs the tab says how to install one, and d says there are none', () => {
    const text = shown(linesOf(press(fixture(), keys('3')).view, fixture(), 60, 20))
    expect(text).toContain(' No packs installed.')
    expect(text).toContain('hunkyard preferences pack install SOURCE')
    expect(press(fixture(), keys('3 d')).view.message).toBe('No packs are installed.')
  })

  test('a click on a pack selects it, its marker column too, and a second click opens the menu', () => {
    const inventory = packFixture()
    const view = press(inventory, keys('3')).view
    const frame = frameOf(view, inventory, 60, 30)
    const tidy = frame.regions.filter(region => region.click.kind === 'row' && region.click.index === 1)
    expect(tidy.length).toBe(3)
    expect(frame.regions.some(region => region.click.kind === 'mark')).toBe(false)
    const selected = clicked(view, inventory, tidy[0]!.from, tidy[0]!.row, 60, 30).view
    expect(selected.packCursor).toBe(1)
    expect(clicked(selected, inventory, tidy[2]!.from, tidy[2]!.row, 60, 30).view.mode).toBe('menu')
  })

  test('a reload clamps the pack cursor', () => {
    const view = press(packFixture(), keys('3 end')).view
    expect(reconcile(view, { ...packFixture(), packs: packFixture().packs.slice(0, 1) }).packCursor).toBe(0)
  })
})

describe('pack actions', () => {
  const cases: { name: string; keys: string[]; op?: Op; message?: string }[] = [
    { name: 'disable a pack', keys: keys('3 d'), op: { type: 'disable', pack: 'shared-backend' } },
    { name: 'enable a pack', keys: keys('3 j d'), op: { type: 'enable', pack: 'shared-tidy' } },
    { name: 'a pack without a source', keys: keys('3 end d'), message: 'Only a pack installed from a source can be turned off; remove it with hunkyard preferences pack remove.' },
    { name: 'enable from the menu', keys: keys('3 j enter enter'), op: { type: 'enable', pack: 'shared-tidy' } },
    { name: 'mute a pack rule', keys: keys('2 j j j j j j z'), op: { type: 'mute', pack: 'shared-backend', id: 'r-imported' } },
    { name: 'unmute a muted rule', keys: keys('2 t t t t end z'), op: { type: 'unmute', pack: 'shared-backend', id: 'r-muted' } },
    { name: 'a personal rule cannot be muted', keys: keys('2 z'), message: 'Only a pack rule can be muted.' },
    { name: 'mute takes one rule', keys: keys('2 j j j j j j space z'), message: 'Mute works on one item at a time; esc clears the marks.' },
  ]
  for (const one of cases) {
    test(one.name, () => {
      const { view, op } = press(packFixture(), one.keys)
      expect(op).toEqual(one.op ?? null)
      expect(view.message).toBe(one.message ?? '')
    })
  }

  const argvs: [Op, string[]][] = [
    [{ type: 'mute', pack: 'shared-backend', id: 'r-imported' }, ['pack', 'mute', 'shared-backend', 'r-imported']],
    [{ type: 'unmute', pack: 'shared-backend', id: 'r-muted' }, ['pack', 'unmute', 'shared-backend', 'r-muted']],
    [{ type: 'enable', pack: 'shared-tidy' }, ['pack', 'enable', 'shared-tidy']],
    [{ type: 'disable', pack: 'shared-backend' }, ['pack', 'disable', 'shared-backend']],
  ]
  for (const [op, argv] of argvs) {
    test(`${op.type} runs hunkyard preferences ${argv.join(' ')}`, () => {
      expect(argvOf(op as Exclude<Op, { type: 'ask' | 'polish' | 'reload' }>)).toEqual(argv)
    })
  }

  for (const [name, sequence] of [
    ['a pack rule', keys('2 j j j j j j')],
    ['a muted pack rule', keys('2 t t t t end')],
    ['a pack', keys('3')],
    ['a disabled pack', keys('3 j')],
  ] as [string, string[]][]) {
    test(`each menu row on ${name} does what its shortcut does`, () => {
      const inventory = packFixture()
      const view = press(inventory, sequence).view
      menuItems(view, inventory).items.forEach((item, at) => {
        const viaMenu = reduceKey({ ...view, mode: 'menu', menuCursor: at }, inventory, 'enter')
        const viaKey = reduceKey(view, inventory, item.key)
        expect(viaMenu.op).toEqual(viaKey.op)
        if (!item.stays) expect(viaMenu.view).toEqual(viaKey.view)
      })
    })
  }
})

describe('a pack rule', () => {
  test('its detail names its pack, its layer and why it is not sent', () => {
    const text = shown(draw(keys('2 j j j j j j'), 60, 40))
    for (const want of ['status    active, 🧱 Backend', 'layer     team pack', 'not sent  a personal rule hides it', 'z mute']) {
      expect(text).toContain(want)
    }
    expect(shown(draw(keys('2 t t t t end'), 60, 40))).toContain('z unmute')
  })

  test('its detail shows graded evidence and language ranking scores', () => {
    const inventory = packFixture()
    const rule = inventory.rules.find(rule => rule.id === 'r-imported')!
    rule.graded = { useful: 3.5, not_useful: 2, ignored: 1, ranks: [{ language: 'go', score: 0.6871 }] }
    const text = shown(linesOf(press(inventory, keys('2 j j j j j j')).view, inventory, 100, 40))
    for (const want of ['followed  1 edit graded so far, too few to judge', 'ignored   1 edit broke it while it was in context', 'useful    ▮▮▯▯▯ 4 times', 'unhelpful 2 times', 'base rank go 0.687']) {
      expect(text).toContain(want)
    }
    expect(shown(draw(keys('2 j j j j j j'), 100, 40))).not.toContain('useful ')
  })

  test('its menu offers Mute under the read-only note', () => {
    const inventory = packFixture()
    const menu = menuItems(press(inventory, keys('2 j j j j j j')).view, inventory)
    expect(menu.readOnly).toBe(true)
    expect(menu.items.map(item => item.label).slice(0, menu.viewStart)).toEqual(['Mute', 'Mark'])
  })
})

describe('the pack and layer filters', () => {
  const cases: [string, string[], string[], string][] = [
    ['a pack', keys('2 b'), ['r-imported'], 'pack 🧱 Backend'],
    ['a pack and its retired rules', keys('2 b t t t t t'), ['r-imported', 'r-muted'], 'pack 🧱 Backend'],
    ['the global layer', keys('2 L'), ['r-cand', 'r-dormant', 'r-active', 'r-core', 'r-conf1', 'r-conf2'], 'layer global'],
    ['the repository layer', keys('2 L L'), ['r-dup1', 'r-dup2'], 'layer repository'],
    ['the pack layer', keys('2 L L L'), ['r-imported'], 'layer team pack'],
  ]
  for (const [name, sequence, ids, summary] of cases) {
    test(name, () => {
      const inventory = packFixture()
      const view = press(inventory, sequence).view
      expect(visibleRules(inventory, view).map(rule => rule.id)).toEqual(ids)
      expect(linesOf(view, inventory, 140, 30)[0]!.text).toContain(summary)
    })
  }

  test('a filter steps back to all', () => {
    const view = press(packFixture(), keys('2 b b L L L L')).view
    expect([view.packFilter, view.layerFilter]).toEqual(['', ''])
  })

  test('without packs or layers they refuse and stay out of the menu', () => {
    expect(press(fixture(), keys('2 b')).view.message).toBe('No rule comes from a pack.')
    expect(press(fixture(), keys('2 L')).view.message).toBe('Every rule ranks in one layer.')
    const labels = menuItems(press(fixture(), keys('2')).view, fixture()).items.map(item => item.label)
    expect(labels.some(label => label.startsWith('Pack') || label.startsWith('Layer'))).toBe(false)
  })

  test('a pack filter that hides every rule names itself and the keys that change it', () => {
    const inventory = { ...packFixture(), rules: packFixture().rules.slice(0, 1) }
    const view = { ...initialView(), tab: 'rules' as const, packFilter: 'shared-backend' }
    const text = shown(linesOf(view, inventory, 60, 20))
    expect(text).toContain('No rules match pack 🧱 Backend;')
    expect(text).toContain('t, o, f, b, L or / change the filters.')
  })
})

describe('parseInventory reads the packs', () => {
  test('list output with packs round-trips, and a null reach becomes []', () => {
    const inventory = packFixture()
    expect(parseInventory(JSON.stringify(inventory))).toEqual(inventory)
    const json = JSON.stringify(inventory).replace('"reach":[]', '"reach":null')
    expect(parseInventory(json)?.packs[0]?.reach).toEqual([])
  })

  test('an inventory without packs reads as none', () => {
    const { packs: _, ...older } = fixture()
    expect(parseInventory(JSON.stringify(older))?.packs).toEqual([])
  })
})
