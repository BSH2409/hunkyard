import { describe, expect, test } from 'claude-code/testing'

import { EMPTY_INVENTORY, initialView, linesOf } from '../hooks/model'
import type { Inventory, Line } from '../types'
import { fixture, keys, press, rule, shown, typed } from './fixture'

const SIZES: [number, number][] = [
  [40, 20],
  [48, 30],
  [60, 40],
]

const LONG = 'Keep test files out of commits and pushes; leave them local unless explicitly requested by the user.'

/** The fixture with long directives, so rows have to cut them. */
function wordy(): Inventory {
  const inventory = fixture()
  inventory.rules = inventory.rules.map(one => ({ ...one, directive: `${one.id} ${LONG}` }))
  inventory.observations = inventory.observations.map(one => ({ ...one, excerpt: `use tabs ${LONG}` }))
  return inventory
}

const draw = (inventory: Inventory, sequence: string[], columns: number, rows: number) => linesOf(press(inventory, sequence).view, inventory, columns, rows)

describe('suggestion rows', () => {
  const rows: [string, string, string, string][] = [
    ['conflict', 'CONFLICT', 'global', 'r-conf1 Keep'],
    ['duplicate', 'DUPLICATE', 'milo +1', 'r-dup1 Keep'],
    ['pending', 'PENDING', 'milo', '"use tabs'],
    ['stale', 'STALE 31d', 'global', 'r-cand Keep'],
  ]
  for (const [columns] of SIZES) {
    rows.forEach(([name, kind, scope, subject], at) => {
      test(`a ${name} row at ${columns} columns says kind, scope and subject`, () => {
        const lines = draw(wordy(), [], columns, 30)
        const row = lines.find(line => line.text.includes(kind) && line.text.includes(subject))
        expect(row).toBeDefined()
        const text = row!.text
        expect(text.indexOf(kind)).toBe(4)
        expect(text.indexOf(scope)).toBeGreaterThan(text.indexOf(kind))
        expect(text.indexOf(subject)).toBeGreaterThan(text.indexOf(scope))
        expect([...text.trimEnd()].length).toBe(columns)
        expect(text.trimEnd().endsWith('…')).toBe(true)
        expect(columns - text.indexOf(subject)).toBeGreaterThanOrEqual(columns / 3)
        expect(lines.indexOf(row!)).toBe(1 + at)
      })
    })
  }

  test('the selected row has the cursor, the marker column and its cursor tone across the column', () => {
    for (const [columns, height] of SIZES) {
      const selected = draw(fixture(), keys('j'), columns, height).filter(line => line.tone === 'cursor')
      expect(selected).toHaveLength(1)
      expect(selected[0]!.text.startsWith('❯   DUPLICATE')).toBe(true)
      expect([...selected[0]!.text].length).toBe(columns)
    }
  })

  test('a rules row is status and directive', () => {
    const lines = draw(wordy(), keys('2 j j'), 40, 20)
    const row = lines.find(line => line.tone === 'cursor')!.text
    expect(row).toMatch(/^❯   active +▯▯▯▯▯ r-active Keep/)
    expect(40 - row.indexOf('r-active')).toBeGreaterThanOrEqual(40 / 3)
  })
})

describe('member blocks', () => {
  /** The first detail line holding text: the detail starts after the list's separator. */
  const at = (lines: Line[], text: string) => {
    const detail = lines.findIndex(line => line.text.startsWith('─'))
    return lines.findIndex((line, row) => row > detail && line.text.includes(text))
  }

  test('a duplicate shows each member, its meta line and the suggestion', () => {
    const lines = draw(fixture(), keys('j'), 48, 30)
    const first = at(lines, 'Directive of r-dup1')
    const second = at(lines, 'Directive of r-dup2')
    expect(lines[first]!.text).toBe('   Directive of r-dup1')
    expect(lines[first + 1]).toEqual({ text: '   milo · active · seen 3× in 2 sessions ·', tone: 'dim' })
    expect(lines[first + 2]).toEqual({ text: '   1 explicit', tone: 'dim' })
    expect(lines[first + 3]!.text.trim()).toBe('')
    expect(second).toBe(first + 4)
    expect(lines[second]!.text).toBe(' ▸ Directive of r-dup2')
    expect(lines[second + 1]).toEqual({ text: '   orion · candidate · seen 1× in 1 session', tone: 'dim' })
    expect(lines[second + 2]!.text.trim()).toBe('')
    expect(lines[second + 3]).toEqual({ text: ' suggested: keep the ▸ rule, scope global', tone: 'dim' })
  })

  test('a conflict marks the selected member', () => {
    expect(at(draw(fixture(), [], 48, 30), '▸ Directive of r-conf1')).toBeGreaterThan(0)
    expect(at(draw(fixture(), keys('tab'), 48, 30), '▸ Directive of r-conf2')).toBeGreaterThan(0)
  })

  test('a long directive wraps under the marker', () => {
    const lines = draw(wordy(), keys('j'), 40, 30)
    const first = at(lines, '▸ r-dup2 Keep')
    expect(first).toBeGreaterThan(0)
    expect(lines[first + 1]!.text.startsWith('   ')).toBe(true)
    expect(lines[first + 1]!.tone).toBeUndefined()
  })

  test('the item keys start with enter actions', () => {
    const text = shown(draw(fixture(), keys('j'), 60, 40))
    expect(text).toContain('enter actions  m merge  d keep separate  space mark\n A ask Claude')
  })
})

describe('empty states', () => {
  test('an empty list says it is clear and how to browse the rules', () => {
    const lines = linesOf(initialView(), EMPTY_INVENTORY, 48, 30)
    expect(lines[1]).toEqual({ text: ' No suggestions.' })
    expect(lines[2]).toEqual({ text: ' 2 browses the rules.', tone: 'dim' })
  })

  test('a store with no rules says so', () => {
    expect(shown(linesOf(press(EMPTY_INVENTORY, keys('2')).view, EMPTY_INVENTORY, 48, 30))).toContain('No rules yet')
  })

  test('filters that hide every rule are named, with the keys that change them', () => {
    const lines = draw(fixture(), [...keys('2 t t t /'), ...typed('zzz'), 'enter'], 48, 30)
    const what = lines.findIndex(line => line.text.includes('No rules match'))
    expect(lines[what]!.text).toBe(' No rules match status core, search "zzz";')
    expect(lines[what + 1]).toEqual({ text: ' t, o, f, b, L or / change the filters.', tone: 'dim' })
  })

  test('the live filter alone is named when nothing else hides the rules', () => {
    const inventory: Inventory = { ...EMPTY_INVENTORY, rules: [rule('r-gone', 'superseded', 'global', '', [])] }
    expect(shown(linesOf(press(inventory, keys('2')).view, inventory, 48, 30))).toContain('No rules match status live;')
  })
})

describe('the menu and the chooser drawn', () => {
  test('menu rows put the shortcut at the right and mark the selected row', () => {
    const lines = draw(fixture(), keys('j enter j'), 48, 30)
    const merge = lines.find(line => line.text.includes('Merge'))!
    expect(merge.text).toMatch(/^ {3}Merge +m$/)
    expect([...merge.text].length).toBe(48)
    const selected = lines.find(line => line.tone === 'cursor' && line.text.includes('Keep separate'))!
    expect(selected.text).toMatch(/^ ▸ Keep separate +d$/)
    const rule = lines.findIndex(line => /^ ─+$/.test(line.text))
    expect(lines[rule + 1]!.text).toMatch(/^ {3}Reload +r$/)
  })

  test('a Keep row has no shortcut and is cut to the row', () => {
    const lines = draw(wordy(), keys('enter'), 40, 20)
    const keep = lines.find(line => line.text.includes('Keep: r-conf1'))!
    expect(keep.text.endsWith('… ')).toBe(true)
    expect([...keep.text].length).toBe(40)
  })

  test('an imported rule says it is read-only above the view rows', () => {
    const text = shown(draw(fixture(), keys('2 j j j j j j enter'), 48, 30))
    expect(text).toMatch(/ ▸ Mark +space\n imported rules are read-only\n ─+\n {3}New rule +n\n {3}Polish: all scopes +P\n {3}Status: live +t/)
  })

  test('the menu keeps the item detail over it and the list above', () => {
    const lines = draw(wordy(), keys('j enter'), 48, 30)
    const text = shown(lines)
    expect(text).toContain('These 2 rules have similar directives')
    expect(text).toContain('▸ Merge')
    expect(lines.filter(line => line.text.includes('CONFLICT') || line.text.includes('PENDING'))).toHaveLength(2)
  })

  test('the Yes/No chooser opens on No', () => {
    const lines = draw(fixture(), keys('2 j j x'), 48, 30)
    expect(lines.find(line => line.text === '   Yes')).toBeDefined()
    expect(lines.find(line => line.text === ' ▸ No')?.tone).toBe('cursor')
  })

  const footers: [string, string[], string][] = [
    ['the menu', keys('enter'), '↑↓ move  enter run  ctrl+g close'],
    ['the chooser', keys('2 x'), '↑↓ move  enter choose  y yes  n no  ctrl+g cancel'],
    ['help', keys('?'), 'any key or click closes help'],
  ]
  test('a narrow chooser footer drops the move hint first', () => {
    expect(draw(fixture(), keys('2 x'), 48, 30).at(-1)?.text).toBe(' …  enter choose  y yes  n no  ctrl+g cancel')
  })

  for (const [name, sequence, want] of footers) {
    test(`the footer of ${name}`, () => {
      expect(draw(fixture(), sequence, 60, 30).at(-1)?.text).toBe(` ${want}`)
    })
  }

  test('help names enter and the arrows', () => {
    const text = shown(draw(fixture(), keys('?'), 60, 40))
    expect(text).toContain('enter actions')
    expect(text).toContain('←→ tab')
    expect(text).toContain('A ask Claude')
  })
})

describe('every mode fits', () => {
  const views: [string, string[]][] = [
    ['the suggestions', []],
    ['a duplicate', keys('j')],
    ['the rules', keys('2')],
    ['the conflict menu', keys('enter')],
    ['the duplicate menu', keys('j enter end')],
    ['a rule menu', keys('2 enter')],
    ['an imported rule menu', keys('2 j j j j j j enter')],
    ['a rescope', keys('2 g')],
    ['a surfaces checklist', keys('2 s')],
    ['an edit', keys('2 e')],
    ['an example', [...keys('2 E'), ...typed(LONG + LONG)]],
    ['a retire chooser', keys('2 x')],
    ['a merge chooser', keys('2 space j space m enter enter enter')],
    ['help', keys('?')],
    ['a refusal', keys('2 j j a')],
  ]
  for (const [columns, rows] of SIZES) {
    for (const [name, sequence] of views) {
      test(`${name} at ${columns}x${rows}`, () => {
        for (const inventory of [fixture(), wordy()]) {
          const lines = draw(inventory, sequence, columns, rows)
          expect(lines).toHaveLength(rows)
          for (const line of lines) expect([...line.text].length).toBeLessThanOrEqual(columns)
        }
      })
    }
  }

  test('the selected menu row is drawn in a short pane', () => {
    for (const [columns, rows] of [
      [40, 12],
      [40, 8],
    ] as const) {
      const lines = draw(wordy(), keys('2 enter end'), columns, rows)
      expect(lines.find(line => line.tone === 'cursor' && line.text.includes('Help'))).toBeDefined()
    }
  })
})

describe('the rule detail', () => {
  const inventory = (): Inventory => {
    const one = fixture()
    one.rules = one.rules.map(r => (r.id === 'r-cand' ? { ...r, examples: ['use has for booleans'], example: { prefer: 'has_x?', avoid: 'x?' } } : r))
    return one
  }

  test('shows the example under the directive and labels what the developer said', () => {
    const text = shown(linesOf(press(inventory(), keys('2')).view, inventory(), 48, 30))
    expect(text).toContain('prefer    has_x?')
    expect(text).toContain('avoid     x?')
    expect(text).toContain('said      use has for booleans')
    expect(text).not.toContain('example   use has')
  })

  test('a rule without an example has no prefer or avoid row', () => {
    const text = shown(linesOf(press(fixture(), keys('2')).view, fixture(), 48, 30))
    expect(text).not.toContain('prefer    ')
    expect(text).not.toContain('avoid     ')
  })
})
