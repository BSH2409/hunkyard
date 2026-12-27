import { describe, expect, test } from 'claude-code/testing'

import {
  EMPTY_INVENTORY,
  argvOf,
  askPromptOf,
  polishPromptOf,
  initialView,
  linesOf,
  parseInventory,
  reconcile,
  reduceKey,
  visibleRules,
} from '../hooks/model'
import type { Inventory, Op, ViewState } from '../types'
import { LIVE, REPO_A, REPO_B, SURFACES, fixture, keys, press, rule, typed } from './fixture'

describe('argvOf', () => {
  const cases: [string, Exclude<Op, { type: 'ask' | 'polish' | 'reload' }>, string[]][] = [
    ['accept', { type: 'accept', id: 'r1' }, ['accept', 'r1']],
    ['pin', { type: 'pin', id: 'r1' }, ['pin', 'r1']],
    ['unpin', { type: 'unpin', id: 'r1' }, ['unpin', 'r1']],
    ['restore', { type: 'restore', id: 'r1' }, ['restore', 'r1']],
    ['retire', { type: 'retire', id: 'r1' }, ['retire', 'r1']],
    ['resolve', { type: 'resolve', id: 'r1' }, ['resolve', 'r1']],
    ['ignore', { type: 'ignore', id: 'obs-1' }, ['ignore', 'obs-1']],
    ['rescope global', { type: 'rescope', id: 'r1', scope: 'global' }, ['rescope', 'r1', '--scope', 'global']],
    [
      'rescope repository',
      { type: 'rescope', id: 'r1', scope: 'repository', repoKey: REPO_A },
      ['rescope', 'r1', '--scope', 'repository', '--repo-key', REPO_A],
    ],
    [
      'merge',
      { type: 'merge', into: 'a', from: ['b', 'c'], directive: 'One rule', scope: 'global' },
      ['merge', '--into', 'a', '--from', 'b', '--from', 'c', '--directive', 'One rule', '--scope', 'global'],
    ],
    ['merge keeping the retained wording and scope', { type: 'merge', into: 'a', from: ['b'] }, ['merge', '--into', 'a', '--from', 'b']],
    [
      'merge into a repository',
      { type: 'merge', into: 'a', from: ['b'], scope: 'repository', repoKey: REPO_B },
      ['merge', '--into', 'a', '--from', 'b', '--scope', 'repository', '--repo-key', REPO_B],
    ],
    ['edit directive', { type: 'edit', id: 'r1', directive: 'New text' }, ['edit', 'r1', '--directive', 'New text']],
    ['edit surfaces', { type: 'edit', id: 'r1', surfaces: ['ruby', 'rails'] }, ['edit', 'r1', '--surface', 'ruby', '--surface', 'rails']],
    ['edit an example', { type: 'edit', id: 'r1', example: { prefer: 'has_x?', avoid: 'x?' } }, ['edit', 'r1', '--prefer', 'has_x?', '--avoid', 'x?']],
    ['edit removing the example', { type: 'edit', id: 'r1', noExample: true }, ['edit', 'r1', '--no-example']],
    [
      'merge with an example',
      { type: 'merge', into: 'a', from: ['b'], example: { prefer: 'has_x?', avoid: 'x?' } },
      ['merge', '--into', 'a', '--from', 'b', '--prefer', 'has_x?', '--avoid', 'x?'],
    ],
    ['merge removing the example', { type: 'merge', into: 'a', from: ['b'], noExample: true }, ['merge', '--into', 'a', '--from', 'b', '--no-example']],
    [
      'create with an example',
      { type: 'create', from: 'obs-1', directive: 'Use tabs', scope: 'global', surfaces: ['ruby'], example: { prefer: 'a', avoid: 'b' } },
      ['create', '--from', 'obs-1', '--directive', 'Use tabs', '--scope', 'global', '--surface', 'ruby', '--prefer', 'a', '--avoid', 'b'],
    ],
    ['separate', { type: 'separate', ids: ['a', 'b'] }, ['separate', 'a', 'b']],
    [
      'create',
      { type: 'create', from: 'obs-1', directive: 'Use tabs', scope: 'repository', repoKey: REPO_A, surfaces: ['testing'] },
      ['create', '--from', 'obs-1', '--directive', 'Use tabs', '--scope', 'repository', '--repo-key', REPO_A, '--surface', 'testing'],
    ],
    [
      'create global',
      { type: 'create', from: 'obs-1', directive: 'Use tabs', scope: 'global', surfaces: ['ruby', 'testing'] },
      ['create', '--from', 'obs-1', '--directive', 'Use tabs', '--scope', 'global', '--surface', 'ruby', '--surface', 'testing'],
    ],
  ]
  for (const [name, op, want] of cases) {
    test(name, () => {
      expect(argvOf(op)).toEqual(want)
    })
  }
})

describe('reduceKey', () => {
  type Case = {
    name: string
    keys: string[]
    inventory?: Inventory
    op?: Op | null
    message?: string
    mode?: ViewState['mode']
    draft?: string
  }

  const pinned = fixture()
  pinned.rules[2] = { ...pinned.rules[2]!, is_pinned: true }
  const fresh: Inventory = {
    ...EMPTY_INVENTORY,
    observations: [{ id: 'obs-1', source: 'claude', excerpt: '', suggested_surfaces: [], captured_at: '' }],
    suggestions: [{ kind: 'observation', key: 'observation:1', rule_ids: [], observation_id: 'obs-1', reason: '' }],
    surfaces: SURFACES,
  }

  const cases: Case[] = [
    { name: 'accept a candidate', keys: keys('2 a'), op: { type: 'accept', id: 'r-cand' } },
    { name: 'accept a dormant rule', keys: keys('2 j a'), op: { type: 'accept', id: 'r-dormant' } },
    { name: 'accept on an active rule', keys: keys('2 j j a'), message: 'candidate or dormant' },
    { name: 'retire confirmed', keys: keys('2 j j x y'), op: { type: 'retire', id: 'r-active' } },
    { name: 'retire declined', keys: keys('2 j j x n'), message: 'not retired', mode: 'browse' },
    { name: 'retire waits for an answer', keys: keys('2 j j x z'), mode: 'confirm' },
    { name: 'pin an unpinned rule', keys: keys('2 j j p'), op: { type: 'pin', id: 'r-active' } },
    { name: 'unpin a pinned rule', keys: keys('2 j j j p'), op: { type: 'unpin', id: 'r-core' } },
    { name: 'unpin follows the inventory', inventory: pinned, keys: keys('2 j j p'), op: { type: 'unpin', id: 'r-active' } },
    {
      name: 'edit the directive',
      keys: [...keys('2 e backspace'), ...typed('E!'), 'enter'],
      op: { type: 'edit', id: 'r-cand', directive: 'Directive of r-canE!' },
      mode: 'browse',
    },
    { name: 'edit cancelled', keys: [...keys('2 e'), ...typed('more'), 'esc'], mode: 'browse' },
    { name: 'edit refuses an empty directive', keys: [...keys('2 e'), ...Array(30).fill('backspace'), 'enter'], message: 'empty', mode: 'editDirective' },
    { name: 'edit surfaces', keys: keys('2 s j space enter'), op: { type: 'edit', id: 'r-cand', surfaces: ['architecture', 'communication'] } },
    { name: 's offers a surface no rule uses', keys: keys('2 s space enter'), op: { type: 'edit', id: 'r-cand', surfaces: ['api', 'communication'] } },
    { name: 'surfaces refuse an empty selection', keys: keys('2 s j j space enter'), message: 'at least one', mode: 'surfaces' },
    { name: 'rescope to the second repository', keys: keys('2 j j g j j enter'), op: { type: 'rescope', id: 'r-active', scope: 'repository', repoKey: REPO_B } },
    { name: 'rescope to global', keys: keys('2 end k g home enter'), op: { type: 'rescope', id: 'r-dup1', scope: 'global' } },
    { name: 'restore a retired rule', keys: keys('2 t t t t u'), op: { type: 'restore', id: 'r-retired' } },
    { name: 'restore a merged rule', keys: keys('2 t t t t j u'), message: 'you retired' },
    { name: 'restore a live rule', keys: keys('2 u'), message: 'you retired' },
    { name: 'edit a retired rule', keys: keys('2 t t t t e'), message: 'retired' },
    { name: 'pin a retired rule', keys: keys('2 t t t t p'), message: 'retired' },
    { name: 'retire a retired rule', keys: keys('2 t t t t x'), message: 'retired' },
    {
      name: 'merge two marked rules',
      keys: keys('2 space j space m j enter enter down enter y'),
      op: { type: 'merge', into: 'r-dormant', from: ['r-cand'], scope: 'repository', repoKey: REPO_A },
    },
    {
      name: 'merge with a new directive',
      keys: [...keys('2 space j space m enter backspace'), ...typed('X'), ...keys('enter enter y')],
      op: { type: 'merge', into: 'r-cand', from: ['r-dormant'], directive: 'Directive of r-canX' },
    },
    { name: 'merge declined', keys: keys('2 space j space m enter enter enter n'), message: 'not merged', mode: 'browse' },
    { name: 'merge cancelled mid-flow', keys: keys('2 space j space m enter esc'), mode: 'browse' },
    { name: 'merge needs two marks', keys: keys('2 space m'), message: 'two' },
    { name: 'unmarking leaves one mark', keys: keys('2 space j space space m'), message: 'two' },
    { name: 'merge a duplicate suggestion', keys: keys('1 j m enter enter enter y'), op: { type: 'merge', into: 'r-dup2', from: ['r-dup1'], scope: 'global' } },
    { name: 'merge a duplicate keeping the other rule', keys: keys('1 j m k enter enter enter y'), op: { type: 'merge', into: 'r-dup1', from: ['r-dup2'], scope: 'global' } },
    { name: 'separate a duplicate', keys: keys('1 j d'), op: { type: 'separate', ids: ['r-dup1', 'r-dup2'] } },
    { name: 'resolve the first conflict member', keys: keys('1 c'), op: { type: 'resolve', id: 'r-conf1' } },
    { name: 'resolve the second conflict member', keys: keys('1 tab c'), op: { type: 'resolve', id: 'r-conf2' } },
    { name: 'tab wraps around the members', keys: keys('1 tab tab c'), op: { type: 'resolve', id: 'r-conf1' } },
    { name: 'ignore an observation', keys: keys('1 j j i'), op: { type: 'ignore', id: 'obs-1' } },
    {
      name: 'create a rule from an observation',
      keys: [...keys('1 j j n backspace backspace backspace backspace'), ...typed('Indent with'), ...keys('enter enter j space j j j space enter y')],
      op: { type: 'create', from: 'obs-1', directive: 'Indent with', scope: 'repository', repoKey: REPO_A, surfaces: ['architecture'] },
    },
    {
      name: 'create a global rule with the excerpt',
      keys: keys('1 j j n enter k enter enter y'),
      op: { type: 'create', from: 'obs-1', directive: 'tabs', scope: 'global', surfaces: ['ruby'] },
    },
    { name: 'create refuses no surfaces', keys: keys('1 j j n enter enter j j j j space enter'), message: 'at least one', mode: 'newRuleSurfaces' },
    {
      name: 'new rule on a fresh store',
      inventory: fresh,
      keys: [...keys('1 n'), ...typed('Use tabs'), ...keys('enter enter space enter y')],
      op: { type: 'create', from: 'obs-1', directive: 'Use tabs', scope: 'global', surfaces: ['api'] },
    },
    { name: 'accept a stale candidate', keys: keys('1 end a'), op: { type: 'accept', id: 'r-cand' } },
    { name: 'retire a stale candidate', keys: keys('1 end x y'), op: { type: 'retire', id: 'r-cand' } },
    { name: 'A asks Claude about the duplicate', keys: keys('1 j A'), op: { type: 'ask', keys: ['duplicate:1'] } },
    { name: 'A asks Claude about an observation', keys: keys('1 j j A'), op: { type: 'ask', keys: ['observation:1'] } },
    { name: 'A does nothing on the Rules tab', keys: keys('2 A'), op: null, message: 'does nothing' },
    { name: 'P asks Claude to polish every scope', keys: keys('2 P'), op: { type: 'polish', scope: '' } },
    { name: 'P polishes the scope the filter shows', keys: keys('2 o o P'), op: { type: 'polish', scope: REPO_A } },
    { name: 'P does nothing in the suggestions', keys: keys('1 P'), op: null, message: 'does nothing' },
    { name: 'A on an empty list', inventory: EMPTY_INVENTORY, keys: keys('A'), op: null, message: 'no suggestions' },
    { name: 'a key that does not fit the item', keys: keys('1 a'), message: 'does nothing' },
    { name: 'reload', keys: keys('r'), op: { type: 'reload' } },
    { name: 'r types inside the editor', keys: keys('2 e r'), op: null, mode: 'editDirective', draft: 'Directive of r-candr' },
    { name: 'help opens', keys: keys('?'), mode: 'help' },
    { name: 'help swallows the next key', keys: keys('? a'), op: null, mode: 'browse', message: '' },
    { name: 'paste into the editor', keys: [...keys('2 e'), 'a b'], mode: 'editDirective', draft: 'Directive of r-canda b' },
    { name: 'paste drops line breaks', keys: [...keys('2 / backspace'), 'du\np'], mode: 'search', draft: 'dup' },
    { name: 'paste without a form runs nothing', keys: [...keys('2'), 'xa'], op: null, mode: 'browse', message: '' },
    { name: 'paste keeps the footer message', keys: [...keys('2 j j a'), 'yy'], message: 'candidate or dormant' },
    { name: 'paste does not confirm a retire', keys: [...keys('2 j j x'), 'yy'], op: null, mode: 'confirm' },
  ]
  for (const key of ['a', 'g', 'e', 's', 'p', 'x', 'u', 'm']) {
    cases.push({ name: `imported rule ${key}`, keys: [...keys('2 j j j j j j'), key], op: null, message: 'imported rules are read-only' })
  }

  for (const one of cases) {
    test(one.name, () => {
      const { view, op } = press(one.inventory ?? fixture(), one.keys)
      expect(op).toEqual(one.op ?? null)
      if (one.message !== undefined) {
        if (one.message === '') expect(view.message).toBe('')
        else expect(view.message).toContain(one.message)
      }
      if (one.mode !== undefined) expect(view.mode).toBe(one.mode)
      if (one.draft !== undefined) expect(view.draft).toBe(one.draft)
    })
  }

  test('an op closes the form', () => {
    const { view, op } = press(fixture(), keys('2 j j g j enter'))
    expect(op?.type).toBe('rescope')
    expect(view.mode).toBe('browse')
    expect(view.form).toBeNull()
  })

  test('a marked merge clears the marks; a suggestion merge does not touch them', () => {
    expect(press(fixture(), keys('2 space j space m enter enter enter y')).view.marks.rules).toEqual([])
    expect(press(fixture(), keys('2 space 1 j m enter enter enter y')).view.marks.rules).toEqual(['r-cand'])
  })

  test('reduceKey leaves the view it is given unchanged', () => {
    const { view } = press(fixture(), keys('2 space s'))
    const before = JSON.stringify(view)
    press(fixture(), keys('j space j space enter'), view)
    press(fixture(), keys('esc space'), view)
    expect(JSON.stringify(view)).toBe(before)
  })

  test('every key on an empty inventory gives no op but reload', () => {
    const all = keys('1 2 j k up down pgup pgdn home end t o f / a g e s p x u space m d c tab n i y enter esc backspace r ? 1 m d c n i a x A')
    for (const tab of ['1', '2']) {
      let view = reduceKey(initialView(), EMPTY_INVENTORY, tab).view
      for (const key of all) {
        const result = reduceKey(view, EMPTY_INVENTORY, key)
        view = result.view
        expect(result.op === null || result.op.type === 'reload').toBe(true)
      }
    }
  })
})

describe('filters', () => {
  const cases: [string, string[], string[]][] = [
    ['live', keys('2'), LIVE],
    ['candidate', keys('2 t'), ['r-cand', 'r-dormant', 'r-dup2']],
    ['active', keys('2 t t'), ['r-active', 'r-imported', 'r-dup1']],
    ['core', keys('2 t t t'), ['r-core']],
    ['retired', keys('2 t t t t'), ['r-retired', 'r-merged']],
    ['all, grouped by scope', keys('2 t t t t t'), [...LIVE.slice(0, 7), 'r-retired', 'r-merged', 'r-dup1', 'r-dup2']],
    ['status wraps to live', keys('2 t t t t t t'), LIVE],
    ['global scope', keys('2 o'), LIVE.slice(0, 7)],
    ['first repository', keys('2 o o'), ['r-dup1']],
    ['second repository', keys('2 o o o'), ['r-dup2']],
    ['scope wraps to all', keys('2 o o o o'), LIVE],
    ['first surface', keys('2 f'), ['r-active']],
    ['second surface', keys('2 f f'), ['r-cand', 'r-core']],
    ['testing surface', keys('2 f f f f f'), ['r-conf1', 'r-conf2', 'r-dup1', 'r-dup2']],
    ['surface wraps to all', keys('2 f f f f f f'), LIVE],
    ['search narrows', [...keys('2 /'), ...typed('DUP'), 'enter'], ['r-dup1', 'r-dup2']],
    ['search cancelled', [...keys('2 /'), ...typed('dup'), 'esc'], LIVE],
    ['search cleared', [...keys('2 /'), ...typed('dup'), ...keys('enter / backspace backspace backspace enter')], LIVE],
    ['filters combine', [...keys('2 t o /'), ...typed('d'), 'enter'], ['r-cand', 'r-dormant']],
  ]
  for (const [name, sequence, want] of cases) {
    test(name, () => {
      const inventory = fixture()
      const { view, op } = press(inventory, sequence)
      expect(op).toBeNull()
      expect(visibleRules(inventory, view).map(one => one.id)).toEqual(want)
    })
  }

  test('a filter change puts the cursor on the first rule', () => {
    expect(press(fixture(), keys('2 j j t')).view.ruleCursor).toBe(0)
  })
})

describe('reconcile', () => {
  const five: Inventory = {
    ...EMPTY_INVENTORY,
    rules: ['r1', 'r2', 'r3', 'r4', 'r5'].map(id => rule(id, 'active', 'global', '', ['naming'])),
  }

  test('a cursor past the end is clamped and vanished marks dropped', () => {
    const { view } = press(five, keys('2 space end space'))
    expect(view.ruleCursor).toBe(4)
    expect(view.marks.rules).toEqual(['r1', 'r5'])
    const two = { ...five, rules: five.rules.slice(0, 2) }
    const after = reconcile(view, two)
    expect(after.ruleCursor).toBe(1)
    expect(after.marks.rules).toEqual(['r1'])
    expect(after.tab).toBe('rules')
  })

  test('an empty inventory puts every cursor at zero', () => {
    const { view } = press(fixture(), keys('1 end 2 end'))
    const after = reconcile(view, EMPTY_INVENTORY)
    expect(after.suggestionCursor).toBe(0)
    expect(after.ruleCursor).toBe(0)
    expect(after.member).toBe(0)
  })

  test('the suggestions cursor is clamped to the suggestions left', () => {
    const inventory = fixture()
    const { view } = press(inventory, keys('1 end'))
    expect(reconcile(view, { ...inventory, suggestions: inventory.suggestions.slice(0, 1) }).suggestionCursor).toBe(0)
  })
})

describe('linesOf', () => {
  const sizes: [number, number][] = [
    [40, 20],
    [60, 30],
  ]
  const views: [string, string[]][] = [
    ['suggestions', []],
    ['rules', keys('2')],
    ['a rule form', keys('2 s')],
    ['a merge confirmation', keys('2 space j space m enter enter enter')],
    ['help', keys('?')],
    ['a refusal', keys('2 j j a')],
  ]
  for (const [columns, rows] of sizes) {
    for (const [name, sequence] of views) {
      test(`${name} fits ${columns}x${rows}`, () => {
        const inventory = fixture()
        const lines = linesOf(press(inventory, sequence).view, inventory, columns, rows)
        expect(lines.length).toBeLessThanOrEqual(rows)
        for (const line of lines) {
          expect([...line.text].length).toBeLessThanOrEqual(columns)
        }
        expect(lines[0]?.text).toContain('Suggestions')
        expect(lines[0]?.text).toContain('Rules')
      })
    }

    test(`one row is selected at ${columns}x${rows}`, () => {
      for (const sequence of [[], keys('2')]) {
        const inventory = fixture()
        const lines = linesOf(press(inventory, sequence).view, inventory, columns, rows)
        expect(lines.filter(line => line.text.startsWith('❯'))).toHaveLength(1)
      }
    })

    test(`an empty inventory at ${columns}x${rows}`, () => {
      const text = linesOf(initialView(), EMPTY_INVENTORY, columns, rows).map(line => line.text).join('\n')
      expect(text).toContain('No suggestions.')
    })
  }

  test('the header counts live rules and the suggestions', () => {
    const header = linesOf(initialView(), fixture(), 60, 30)[0]?.text ?? ''
    expect(header).toContain('Suggestions 4')
    expect(header).toContain('Rules 9')
  })

  test('a stale row shows the age from the inventory', () => {
    const text = linesOf(initialView(), fixture(), 60, 30).map(line => line.text).join('\n')
    expect(text).toContain('STALE')
    expect(text).toContain('31d')
  })

  test('the surfaces checklist offers the inventory surfaces', () => {
    const inventory = { ...fixture(), surfaces: [...SURFACES, 'wordpress'] }
    const text = linesOf(press(inventory, keys('2 s end')).view, inventory, 60, 30).map(line => line.text).join('\n')
    expect(text).toContain('[ ] wordpress')
    expect(text).toContain('[x] communication')
  })

  test('suggestions keys include asking Claude', () => {
    const text = linesOf(press(fixture(), keys('1 j')).view, fixture(), 60, 30).map(line => line.text).join('\n')
    expect(text).toContain('m merge')
    expect(text).toContain('d keep separate')
    expect(text).toContain('A ask Claude')
  })

  test('help lists asking Claude', () => {
    const text = linesOf(press(fixture(), keys('?')).view, fixture(), 60, 40).map(line => line.text).join('\n')
    expect(text).toContain('A ask Claude')
    expect(text).toContain('P polish')
  })

  test('forms and help name ctrl+g for leaving a form', () => {
    const shown = (view: ViewState, rows: number) => linesOf(view, fixture(), 60, rows).map(line => line.text).join('\n')
    expect(shown(press(fixture(), keys('?')).view, 40)).toContain('ctrl+g leave a form')
    for (const typed of ['2 e', '2 g', '2 s']) {
      const text = shown(press(fixture(), keys(typed)).view, 30)
      expect(text).toContain('ctrl+g cancel')
      expect(text).not.toContain('esc cancel')
    }
  })

  test('a message replaces the hints', () => {
    const lines = linesOf(press(fixture(), keys('2 j j a')).view, fixture(), 60, 30)
    expect(lines.at(-1)?.text).toContain('Only candidate or dormant rules can be accepted.')
  })

  test('tiny sizes still fit', () => {
    for (const [columns, rows] of [
      [1, 1],
      [8, 3],
      [20, 5],
    ] as const) {
      const lines = linesOf(press(fixture(), keys('2 s')).view, fixture(), columns, rows)
      expect(lines.length).toBeLessThanOrEqual(rows)
      for (const line of lines) expect([...line.text].length).toBeLessThanOrEqual(columns)
    }
    expect(linesOf(initialView(), fixture(), 40, 0)).toEqual([])
  })

  test('a short pane keeps the open form before the list', () => {
    const text = linesOf(press(fixture(), keys('2 s')).view, fixture(), 20, 5).map(line => line.text).join('\n')
    expect(text).toContain('▸ [ ] api')
  })

  test('the editor shows its title and the draft', () => {
    const text = linesOf(press(fixture(), keys('1 j j n')).view, fixture(), 40, 12).map(line => line.text).join('\n')
    expect(text).toContain('New rule')
    expect(text).toContain('directive: tabs█')
  })
})

describe('parseInventory', () => {
  test('not JSON is null', () => {
    expect(parseInventory('not json')).toBeNull()
  })

  test('JSON that is not an inventory is null', () => {
    expect(parseInventory('{"status":"usage"}')).toBeNull()
    expect(parseInventory('[]')).toBeNull()
  })

  test('list output round-trips', () => {
    const inventory = fixture()
    expect(parseInventory(JSON.stringify(inventory))).toEqual(inventory)
  })

  test('an empty store parses to the empty inventory', () => {
    const stdout =
      '{"generation_id":"","rules":[],"observations":[],"suggestions":[],"repositories":[],"surfaces":["api","testing"],"core_load":[{"scope_kind":"global","rules":0,"estimated_tokens":0,"budget_tokens":600}]}\n'
    expect(parseInventory(stdout)).toEqual({
      ...EMPTY_INVENTORY,
      surfaces: ['api', 'testing'],
      core_load: [{ scope_kind: 'global', rules: 0, estimated_tokens: 0, budget_tokens: 600 }],
    })
  })

  test('null lists from the engine become empty lists', () => {
    const inventory = fixture()
    const json = JSON.stringify(inventory).replace('"guard_ids":[]', '"guard_ids":null')
    expect(parseInventory(json)?.rules[0]?.guard_ids).toEqual([])
  })
})

describe('askPromptOf', () => {
  test('a duplicate names its rules and asks merge or separate', () => {
    const prompt = askPromptOf(fixture(), 'duplicate:1')
    for (const text of ['r-dup1', 'Directive of r-dup1', 'r-dup2', 'Directive of r-dup2']) {
      expect(prompt).toContain(text)
    }
    expect(prompt).toMatch(/recommend/i)
    expect(prompt).toContain('merge')
    expect(prompt).toContain('wording')
    expect(prompt).toContain('scope')
    expect(prompt).toContain('separate')
    expect(prompt).toContain('Do not run hunkyard preferences commands that change rules; I will apply your recommendation in the Yard pane.')
  })

  test('a conflict names both rules', () => {
    const prompt = askPromptOf(fixture(), 'conflict:1')
    expect(prompt).toContain('Directive of r-conf1')
    expect(prompt).toContain('Directive of r-conf2')
    expect(prompt).toContain('Do not run hunkyard preferences commands that change rules; I will apply your recommendation in the Yard pane.')
  })

  test('an observation quotes its excerpt', () => {
    expect(askPromptOf(fixture(), 'observation:1')).toContain('tabs')
  })

  test('an unknown key gives no prompt', () => {
    expect(askPromptOf(fixture(), 'duplicate:gone')).toBe('')
  })
})

describe('polishPromptOf', () => {
  const cases: [string, string, string, string][] = [
    ['every scope', '', 'all of them, 8 rules in 3 scopes', '--scope repository --repo-key KEY'],
    ['the global scope', 'global', 'the global rules only, 6 rules', '--scope global'],
    ['one repository', REPO_A, `the rules of repository milo only (repo_key ${REPO_A}), 1 rule.`, `--scope repository --repo-key ${REPO_A}`],
  ]
  for (const [name, scope, what, listed] of cases) {
    test(`${name} names the skill, what to polish and that nothing is changed`, () => {
      const prompt = polishPromptOf(fixture(), scope)
      expect(prompt).toContain('with the hunkyard skill')
      expect(prompt).toContain(what)
      expect(prompt).toContain(`hunkyard preferences list ${listed} --json`)
      expect(prompt).toContain('Do not run hunkyard preferences commands that change rules; I will apply your recommendation in the Yard pane.')
    })
  }

  test('a scope without rules of your own gives no prompt', () => {
    expect(polishPromptOf(fixture(), 'falcon-0123456789ab')).toBe('')
    const imported = { ...fixture(), rules: fixture().rules.map(rule => ({ ...rule, is_editable: false })) }
    expect(polishPromptOf(imported, '')).toBe('')
  })
})

describe('the example form', () => {
  const withExample = (): Inventory => {
    const inventory = fixture()
    inventory.rules = inventory.rules.map(one => (one.id === 'r-dormant' ? { ...one, example: { prefer: 'has_x?', avoid: 'x?' } } : one))
    return inventory
  }
  const cases: { name: string; keys: string[]; op?: Op | null; mode?: ViewState['mode']; draft?: string; message?: string }[] = [
    { name: 'a rule without one starts on prefer', keys: keys('2 E'), mode: 'examplePrefer', draft: '' },
    { name: 'a rule with one asks first', keys: keys('2 j E'), mode: 'exampleChoice' },
    { name: 'changing prefills prefer', keys: keys('2 j E enter'), mode: 'examplePrefer', draft: 'has_x?' },
    { name: 'then avoid', keys: keys('2 j E enter enter'), mode: 'exampleAvoid', draft: 'x?' },
    { name: 'set', keys: [...keys('2 E'), ...typed('can_x?'), 'enter', ...typed('x_ok?'), 'enter'], op: { type: 'edit', id: 'r-cand', example: { prefer: 'can_x?', avoid: 'x_ok?' } }, mode: 'browse' },
    { name: 'replace', keys: [...keys('2 j E enter backspace'), ...typed('!'), ...keys('enter enter')], op: { type: 'edit', id: 'r-dormant', example: { prefer: 'has_x!', avoid: 'x?' } } },
    { name: 'remove', keys: keys('2 j E j enter'), op: { type: 'edit', id: 'r-dormant', noExample: true }, mode: 'browse' },
    { name: 'cancel', keys: keys('2 j E enter esc'), op: null, mode: 'browse' },
    { name: 'an empty side', keys: keys('2 E enter'), message: 'The prefer side cannot be empty.', mode: 'examplePrefer' },
    { name: 'a side too long', keys: [...keys('2 E'), ...typed('x'.repeat(161)), 'enter'], message: 'The prefer side can be at most 160 characters.', mode: 'examplePrefer' },
    { name: 'an imported rule', keys: keys('2 j j j j j j E'), message: 'read-only', mode: 'browse' },
  ]
  for (const tc of cases) {
    test(tc.name, () => {
      const { view, op } = press(withExample(), tc.keys)
      if (tc.op !== undefined) expect(op).toEqual(tc.op)
      if (tc.mode) expect(view.mode).toBe(tc.mode)
      if (tc.draft !== undefined) expect(view.draft).toBe(tc.draft)
      if (tc.message) expect(view.message).toContain(tc.message)
    })
  }

  test('the prefer step shows its counter and the title', () => {
    const text = linesOf(press(withExample(), [...keys('2 E'), ...typed('has_x?')]).view, withExample(), 48, 30)
      .map(line => line.text)
      .join('\n')
    expect(text).toContain('Example · the way the rule asks for')
    expect(text).toContain('prefer: has_x?█')
    expect(text).toContain('6/160')
  })

  test('the choice lists change and remove', () => {
    const text = linesOf(press(withExample(), keys('2 j E')).view, withExample(), 48, 30)
      .map(line => line.text)
      .join('\n')
    expect(text).toContain('▸ Change the example')
    expect(text).toContain('Remove the example')
  })
})
