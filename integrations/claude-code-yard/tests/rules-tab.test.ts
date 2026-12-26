import { describe, expect, test } from 'claude-code/testing'

import { EMPTY_INVENTORY, argvOf, clicked, frameOf, linesOf, menuItems, reduceKey, scrolled, visibleRules } from '../hooks/model'
import type { Inventory, Line, Region, ViewState } from '../types'
import { REPO_A, REPO_B, SURFACES, fixture, keys, press, rule, typed } from './fixture'

const COLUMNS = [40, 48, 60]

const draw = (inventory: Inventory, sequence: string[], columns: number, rows: number) => linesOf(press(inventory, sequence).view, inventory, columns, rows)

/** The Go terminal UI's grouped fixture (internal/yardtui/view_test.go): two rules of milo, one of orion and three global ones, interleaved. */
const grouped = (): Inventory => ({
  ...EMPTY_INVENTORY,
  rules: [
    rule('o1', 'active', 'repository', REPO_B, ['naming']),
    rule('g1', 'active', 'global', '', ['naming']),
    rule('m1', 'active', 'repository', REPO_A, ['naming']),
    rule('g2', 'active', 'global', '', ['naming']),
    rule('m2', 'active', 'repository', REPO_A, ['naming']),
    rule('g3', 'active', 'global', '', ['naming']),
  ],
  repositories: [REPO_A, REPO_B],
  surfaces: SURFACES,
})

const searched = (text: string) => [...keys('2 /'), ...typed(text), 'enter']

describe('the filters in the header', () => {
  const cases: [string, string[], number, string][] = [
    ['default at 50', keys('2'), 50, ' Yard   Suggestions 4  [Rules 9]  Packs 0'],
    ['default at 58', keys('2'), 58, ' Yard   Suggestions 4  [Rules 9]  Packs 0       scope all '],
    ['default at 70', keys('2'), 70, ' Yard   Suggestions 4  [Rules 9]  Packs 0     status live · scope all '],
    ['one scope at 58', keys('2 o o'), 58, ' Yard   Suggestions 4  [Rules 9]  Packs 0      scope milo '],
    ['one scope at 70', keys('2 o o'), 70, ' Yard   Suggestions 4  [Rules 9]  Packs 0    status live · scope milo '],
    ['a set status at 64 outlasts the default scope', keys('2 t'), 64, ' Yard   Suggestions 4  [Rules 9]  Packs 0      status candidate '],
    ['the title gives way to the tabs at 40', keys('2'), 40, ' Suggestions 4  [Rules 9]  Packs 0'],
    ['a search at 70', searched('dup'), 70, ' Yard   Suggestions 4  [Rules 9]  Packs 0           scope all · "dup" '],
    ['a search too long for the room at 50', searched('a much longer search'), 50, ' Yard   Suggestions 4  [Rules 9]  Packs 0'],
    ['Suggestions shows no filters', [], 60, ' Yard  [Suggestions 4]  Rules 9   Packs 0'],
  ]
  for (const [name, sequence, columns, want] of cases) {
    test(name, () => {
      expect(draw(fixture(), sequence, columns, 30)[0]).toEqual({ text: want })
    })
  }

  test('a wide pane shows every part, the count only when the filters narrow the list', () => {
    expect(draw(fixture(), keys('2'), 90, 30)[0]!.text).toMatch(/ {3}status live · scope all · surface all $/)
    expect(draw(fixture(), searched('dup'), 100, 30)[0]!.text).toMatch(/ {3}2 of 9 · status live · scope all · surface all · "dup" $/)
    // The retired filter counts the retired rules it shows.
    expect(draw(fixture(), keys('2 t t t t'), 100, 30)[0]!.text).toMatch(/ {3}2 of 11 · status retired · scope all · surface all $/)
  })

  test('the parts are whole at every width: a part that does not fit is dropped, never cut', () => {
    const parts = new Set(['2 of 9', 'status live', 'scope all', 'surface all', '"dup"'])
    for (let columns = 26; columns <= 100; columns += 1) {
      const header = draw(fixture(), searched('dup'), columns, 30)[0]!.text
      expect([...header].length).toBeLessThanOrEqual(columns)
      const summary = header.slice(' Yard   Suggestions 4  [Rules 9]  Packs 0'.length).trim()
      if (summary === '') continue
      for (const part of summary.split(' · ')) expect(parts.has(part)).toBe(true)
    }
  })

  test('the filter line is gone: the list starts under the header', () => {
    const lines = draw(fixture(), keys('2'), 48, 30)
    expect(lines[1]!.text).toMatch(/^── global · 7 ─+$/)
    expect(lines.some(line => line.text.includes('status:'))).toBe(false)
  })

  const claimed: Record<string, string> = { t: 'status ', o: 'scope ', f: 'surface ', '/': '"' }
  for (const columns of [60, 100]) {
    test(`at ${columns} columns each filter shown is a click on its key`, () => {
      const inventory = fixture()
      const view = press(inventory, searched('dup')).view
      const frame = frameOf(view, inventory, columns, 30)
      const filters = frame.regions.filter(region => region.row === 0 && region.click.kind === 'key' && claimed[region.click.key])
      expect(filters.length).toBeGreaterThan(0)
      for (const region of filters) {
        const key = (region.click as { key: string }).key
        expect([...frame.lines[0]!.text].slice(region.from, region.to).join('')).toContain(claimed[key]!)
        expect(clicked(view, inventory, region.from, 0, columns, 30)).toEqual(reduceKey(view, inventory, key))
      }
    })
  }

  test('the count is no click, and an open form leaves the filters unclickable', () => {
    const inventory = fixture()
    const count = frameOf(press(inventory, searched('dup')).view, inventory, 100, 30)
    const at = count.lines[0]!.text.indexOf('2 of 9')
    expect(count.regions.some(region => region.row === 0 && region.from <= at && at < region.to)).toBe(false)
    const form = frameOf(press(inventory, keys('2 e')).view, inventory, 100, 30)
    expect(form.regions.filter(region => region.row === 0)).toEqual([])
  })
})

describe('rules grouped by scope', () => {
  /** The list's rows under the header, up to the separator, without the blank rows that fill the list's room. */
  const listRows = (lines: Line[]) => lines.slice(1, lines.findIndex(line => /^─+( \d+\/\d+ ─)?$/.test(line.text))).filter(line => line.text.trim() !== '')

  test('global first, then repositories by short name, each under a dim header with its count', () => {
    for (const columns of COLUMNS) {
      const rows = listRows(draw(grouped(), keys('2'), columns, 30))
      expect(rows.map(line => line.text.trimEnd())).toEqual([
        '── global · 3 ' + '─'.repeat(columns - 14),
        '❯   active     ▯▯▯▯▯ Directive of g1',
        '    active     ▯▯▯▯▯ Directive of g2',
        '    active     ▯▯▯▯▯ Directive of g3',
        '── milo · 2 ' + '─'.repeat(columns - 12),
        '    active     ▯▯▯▯▯ Directive of m1',
        '    active     ▯▯▯▯▯ Directive of m2',
        '── orion · 1 ' + '─'.repeat(columns - 13),
        '    active     ▯▯▯▯▯ Directive of o1',
      ])
      expect(rows.filter(line => line.text.startsWith('──')).every(line => line.tone === 'dim')).toBe(true)
    }
  })

  test('the cursor indexes the rules in that order', () => {
    expect(visibleRules(grouped(), press(grouped(), keys('2')).view).map(one => one.id)).toEqual(['g1', 'g2', 'g3', 'm1', 'm2', 'o1'])
  })

  test('one scope shown keeps its header', () => {
    const rows = listRows(draw(grouped(), keys('2 o o'), 48, 30))
    expect(rows.map(line => line.text.replace(/ ─+$/, '').trimEnd())).toEqual(['── milo · 2', '❯   active     ▯▯▯▯▯ Directive of m1', '    active     ▯▯▯▯▯ Directive of m2'])
  })

  test('a status filter counts what it shows', () => {
    const rows = listRows(draw(fixture(), keys('2 t'), 48, 30)).map(line => line.text)
    expect(rows.filter(text => text.startsWith('──')).map(text => text.replace(/ ─+$/, ''))).toEqual(['── global · 2', '── orion · 1'])
  })

  test('the rows have no scope column', () => {
    const selected = draw(fixture(), keys('2 end'), 40, 20).find(line => line.tone === 'cursor')!.text
    expect(selected).toBe('❯   candidate  ▯▯▯▯▯ Directive of r-dup2'.padEnd(40))
  })

  const moves: [string, string[], string][] = [
    ['j from the last global rule', keys('2 j j j'), 'm1'],
    ['k from the first milo rule', keys('2 j j j k'), 'g3'],
    ['end', keys('2 end'), 'o1'],
    ['home', keys('2 end home'), 'g1'],
    ['pgdn', keys('2 pgdn'), 'o1'],
    ['pgup', keys('2 end pgup'), 'g1'],
  ]
  for (const [name, sequence, id] of moves) {
    test(`${name} lands on ${id}, never on a header`, () => {
      const lines = draw(grouped(), sequence, 48, 30)
      const selected = lines.filter(line => line.tone === 'cursor')
      expect(selected).toHaveLength(1)
      expect(selected[0]!.text).toContain(`Directive of ${id}`)
    })
  }

  test('the position counts rules only', () => {
    for (const [sequence, want] of [
      [keys('2'), '1/6'],
      [keys('2 j j j'), '4/6'],
      [keys('2 end'), '6/6'],
    ] as const) {
      const separator = draw(grouped(), sequence, 48, 10).find(line => /^─+ \d+\/\d+ ─$/.test(line.text))
      expect(separator?.text.endsWith(` ${want} ─`)).toBe(true)
    }
  })

  test('the window starts on a group header rather than on its first rule', () => {
    // Eight rows leave the list three: without the header the window would start on m1.
    const lines = draw(grouped(), keys('2 j j j j'), 48, 8)
    const shown = lines.slice(1, 4).map(line => line.text.trimEnd())
    expect(shown.some(text => text.startsWith('── milo · 2'))).toBe(true)
    expect(lines.find(line => line.tone === 'cursor')?.text).toContain('Directive of m2')
  })

  const headerOf = (frame: ReturnType<typeof frameOf>, label: string): Region =>
    frame.regions.find(region => region.click.kind === 'header' && frame.lines[region.row]!.text.startsWith(label))!

  for (const columns of COLUMNS) {
    test(`at ${columns} columns a click selects by rule, a header click does nothing, the wheel over a header moves`, () => {
      const inventory = grouped()
      let view = press(inventory, keys('2')).view
      const frame = frameOf(view, inventory, columns, 30)
      const m1 = frame.regions.find(region => region.click.kind === 'row' && region.click.index === 3)!
      expect(frame.lines[m1.row]!.text).toContain('Directive of m1')
      view = clicked(view, inventory, 5, m1.row, columns, 30).view
      expect(view.ruleCursor).toBe(3)

      const milo = headerOf(frameOf(view, inventory, columns, 30), '── milo')
      expect(clicked(view, inventory, milo.from + 2, milo.row, columns, 30)).toEqual({ view, op: null })
      expect(scrolled(view, inventory, milo.from + 2, milo.row, 1, columns, 30).view.ruleCursor).toBe(5)
    })
  }

  test('a header is no click with a form open', () => {
    const inventory = grouped()
    const frame = frameOf(press(inventory, keys('2 e')).view, inventory, 48, 30)
    expect(frame.regions.some(region => region.click.kind === 'header')).toBe(false)
  })
})

describe('a rule added by hand', () => {
  const fill = (directive: string) => [...keys('2 n'), ...typed(directive)]

  const cases: { name: string; keys: string[]; op?: unknown; mode?: ViewState['mode']; message?: string; draft?: string }[] = [
    { name: 'n opens the form empty', keys: keys('2 n'), mode: 'newRuleDirective', draft: '' },
    {
      name: 'directive, scope, surfaces and yes create it',
      keys: [...fill('Use tabs'), ...keys('enter j enter space j space enter y')],
      op: { type: 'create', directive: 'Use tabs', scope: 'repository', repoKey: REPO_A, surfaces: ['api', 'architecture'] },
      mode: 'browse',
    },
    {
      name: 'the scope the filter shows is preselected',
      keys: [...keys('2 o o o n'), ...typed('X'), ...keys('enter enter space enter y')],
      op: { type: 'create', directive: 'X', scope: 'repository', repoKey: REPO_B, surfaces: ['api'] },
    },
    {
      name: 'the global filter preselects global',
      keys: [...keys('2 o n'), ...typed('X'), ...keys('enter enter space enter y')],
      op: { type: 'create', directive: 'X', scope: 'global', surfaces: ['api'] },
    },
    { name: 'an empty directive is refused', keys: keys('2 n enter'), mode: 'newRuleDirective', message: 'A directive cannot be empty.' },
    {
      name: 'a directive past 240 characters is refused',
      keys: [...fill('x'.repeat(241)), 'enter'],
      mode: 'newRuleDirective',
      message: 'A directive can be at most 240 characters.',
      draft: 'x'.repeat(241),
    },
    { name: '240 characters are taken', keys: [...fill('x'.repeat(240)), 'enter'], mode: 'newRuleScope' },
    { name: 'no surface is refused', keys: [...fill('X'), ...keys('enter enter enter')], mode: 'newRuleSurfaces', message: 'Choose at least one surface.' },
    { name: 'no declines', keys: [...fill('X'), ...keys('enter enter space enter n')], mode: 'browse', message: 'Rule not created.' },
    { name: 'ctrl+g leaves it', keys: [...fill('X'), ...keys('enter esc')], mode: 'browse', message: '' },
    { name: 'n on Suggestions is not it', keys: keys('1 n'), mode: 'browse', message: 'does nothing' },
  ]
  for (const tc of cases) {
    test(tc.name, () => {
      const { view, op } = press(fixture(), tc.keys)
      expect(op).toEqual(tc.op ?? null)
      if (tc.mode) expect(view.mode).toBe(tc.mode)
      if (tc.draft !== undefined) expect(view.draft).toBe(tc.draft)
      if (tc.message !== undefined) {
        if (tc.message === '') expect(view.message).toBe('')
        else expect(view.message).toContain(tc.message)
      }
    })
  }

  test('the edit and merge directives share the limit', () => {
    expect(press(fixture(), [...keys('2 e'), ...typed('x'.repeat(240)), 'enter']).view.message).toBe('A directive can be at most 240 characters.')
    expect(press(fixture(), [...keys('2 space j space m enter'), ...typed('x'.repeat(240)), 'enter']).view.message).toBe('A directive can be at most 240 characters.')
  })

  test('the argv adds a rule without --from', () => {
    expect(argvOf({ type: 'create', directive: 'Use tabs', scope: 'repository', repoKey: REPO_A, surfaces: ['ruby', 'testing'] })).toEqual([
      'create',
      '--directive',
      'Use tabs',
      '--scope',
      'repository',
      '--repo-key',
      REPO_A,
      '--surface',
      'ruby',
      '--surface',
      'testing',
    ])
    expect(argvOf({ type: 'create', directive: 'Use tabs', scope: 'global', surfaces: ['ruby'] })).toEqual(['create', '--directive', 'Use tabs', '--scope', 'global', '--surface', 'ruby'])
  })

  for (const columns of COLUMNS) {
    test(`at ${columns} columns the first step shows the title, the field and the n/240 counter`, () => {
      const lines = draw(fixture(), [...keys('2 n'), ...typed('Use tabs')], columns, 30)
      const text = lines.map(line => line.text)
      expect(text).toContain(' New rule')
      expect(text).toContain(' directive: Use tabs█')
      expect(lines.find(line => line.text.trimEnd().endsWith('8/240'))).toEqual({ text: ' ' + ' '.repeat(columns - 1 - 5) + '8/240', tone: 'dim' })
      expect(lines.at(-1)?.text).toBe(' enter confirm  ctrl+g cancel')
    })
  }

  test('the counter follows a long directive as it wraps', () => {
    const lines = draw(fixture(), [...keys('2 n'), ...typed('x'.repeat(100))], 40, 30)
    expect(lines.some(line => line.text.trimEnd().endsWith('100/240'))).toBe(true)
  })

  test('the menu row runs it, and the Rules tab lists New rule and Polish before the filters', () => {
    const inventory = fixture()
    const view = press(inventory, keys('2')).view
    const { items, viewStart } = menuItems(view, inventory)
    expect(items.slice(viewStart).map(item => item.label)).toEqual(['New rule', 'Polish: all scopes', 'Status: live', 'Scope: all', 'Surface: all', 'Search', 'Reload', 'Help'])
    const at = items.findIndex(item => item.label === 'New rule')
    expect(items[at]!.shortcut).toBe('n')
    expect(reduceKey({ ...view, mode: 'menu', menuCursor: at }, inventory, 'enter')).toEqual(reduceKey(view, inventory, 'n'))
  })

  test('help has a Rules tab section, and the footer puts its keys with the global ones', () => {
    const help = draw(fixture(), keys('2 ?'), 60, 40).map(line => line.text)
    expect(help).toContain(' Rules tab n new rule  P polish  C compliance')
    expect(help).toContain('           U sort by useful')
    expect(draw(fixture(), keys('2'), 116, 30).at(-1)?.text).toBe(' t status  o scope  f surface  / search  n new rule  P polish  1 suggestions  2 rules  3 packs  r reload  ? help')
  })
})
