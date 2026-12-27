import { describe, expect, test } from 'claude-code/testing'

import { askPromptOf, batchFinished, batchItemDone, linesOf, menuItems, nextBatchItem, reconcile, reduceKey } from '../hooks/model'
import type { CommandOp, Inventory, ViewState } from '../types'
import { REPO_A, fixture, keys, packFixture, press, shown } from './fixture'

/**
 * The fixture suggestions with three more stale candidates: on a dormant rule, an
 * active one and an imported one. Marked from the top, "1 space shift+end"
 * marks all seven items.
 */
function staleInventory(): Inventory {
  const inventory = fixture()
  ;['r-dormant', 'r-active', 'r-imported'].forEach((id, at) => {
    inventory.suggestions.push({ kind: 'stale_candidate', key: `stale_candidate:${2 + at}`, rule_ids: [id], reason: '', age_days: 40 })
  })
  return inventory
}

const idOf = (op: CommandOp) => ('id' in op ? op.id : '')

/**
 * Runs the batch the view holds through to its end as the hooks module
 * does: each item's command is refused with refusals[its rule or
 * observation], and the inventory read at the end is the same.
 */
function batched(view: ViewState, inventory: Inventory, refusals: Record<string, string> = {}): { view: ViewState; ops: CommandOp[] } {
  const ops: CommandOp[] = []
  while (view.batch) {
    const next = nextBatchItem(view)
    if (!next.item) return { view: batchFinished(reconcile(next.view, inventory)), ops }
    ops.push(next.item.op)
    view = batchItemDone(next.view, refusals[idOf(next.item.op)] ?? '')
  }
  return { view, ops }
}

const accept = (id: string): CommandOp => ({ type: 'accept', id })

const ACCEPT_REFUSAL = 'Only candidate or dormant rules can be accepted; this rule is active.'

describe('batches', () => {
  const cases: { name: string; inventory?: Inventory; keys: string[]; refusals?: Record<string, string>; ops: CommandOp[]; message: string; marks: string[] }[] = [
    {
      name: 'suggestions accept takes the stale candidates it can accept',
      inventory: staleInventory(),
      keys: keys('1 space shift+end a'),
      ops: [accept('r-cand'), accept('r-dormant')],
      message: 'Accepted 2, skipped 5.',
      marks: ['conflict:1', 'duplicate:1', 'observation:1', 'stale_candidate:3', 'stale_candidate:4'],
    },
    {
      name: 'suggestions ignore takes the pending observations',
      inventory: staleInventory(),
      keys: keys('1 space shift+end i'),
      ops: [{ type: 'ignore', id: 'obs-1' }],
      message: 'Ignored 1, skipped 6.',
      marks: ['conflict:1', 'duplicate:1', 'stale_candidate:1', 'stale_candidate:2', 'stale_candidate:3', 'stale_candidate:4'],
    },
    {
      name: 'suggestions keep separate takes the duplicates',
      keys: keys('1 space J d'),
      ops: [{ type: 'separate', ids: ['r-dup1', 'r-dup2'] }],
      message: 'Kept 1 separate, skipped 1.',
      marks: ['conflict:1'],
    },
    {
      name: 'suggestions retire asks once for the stale candidates it can retire',
      inventory: staleInventory(),
      keys: keys('1 space shift+end x y'),
      ops: [
        { type: 'retire', id: 'r-cand' },
        { type: 'retire', id: 'r-dormant' },
        { type: 'retire', id: 'r-active' },
      ],
      message: 'Retired 3, skipped 4.',
      marks: ['conflict:1', 'duplicate:1', 'observation:1', 'stale_candidate:4'],
    },
    {
      name: 'rules accept skips what it cannot accept',
      keys: keys('2 space J J a'),
      ops: [accept('r-cand'), accept('r-dormant')],
      message: 'Accepted 2, skipped 1.',
      marks: ['r-active'],
    },
    {
      name: 'a refusal does not stop the rest and keeps its mark',
      keys: keys('2 space J J J a'),
      refusals: { 'r-cand': ACCEPT_REFUSAL },
      ops: [accept('r-cand'), accept('r-dormant')],
      message: `Accepted 1, skipped 2; 1 refused: ${ACCEPT_REFUSAL}`,
      marks: ['r-active', 'r-cand', 'r-core'],
    },
    {
      name: 'refusals are counted and the first one told',
      keys: keys('2 space J a'),
      refusals: { 'r-cand': 'First.', 'r-dormant': 'Second.' },
      ops: [accept('r-cand'), accept('r-dormant')],
      message: 'Accepted 0; 2 refused: First.',
      marks: ['r-cand', 'r-dormant'],
    },
    {
      name: 'pin pins the unpinned rules',
      keys: keys('2 space J J J p'),
      ops: [
        { type: 'pin', id: 'r-cand' },
        { type: 'pin', id: 'r-dormant' },
        { type: 'pin', id: 'r-active' },
      ],
      message: 'Pinned 3, skipped 1.',
      marks: ['r-core'],
    },
    {
      name: 'pin unpins when every rule it can change is pinned',
      keys: keys('2 j j j space j j j space p'),
      ops: [{ type: 'unpin', id: 'r-core' }],
      message: 'Unpinned 1, skipped 1.',
      marks: ['r-imported'],
    },
    {
      name: 'restore takes the rules the user retired',
      keys: keys('2 t t t t space J u'),
      ops: [{ type: 'restore', id: 'r-retired' }],
      message: 'Restored 1, skipped 1.',
      marks: ['r-merged'],
    },
    {
      name: 'rescope moves every marked rule to the scope chosen once',
      keys: keys('2 space end k space j space g home j enter'),
      ops: [
        { type: 'rescope', id: 'r-cand', scope: 'repository', repoKey: REPO_A },
        { type: 'rescope', id: 'r-dup2', scope: 'repository', repoKey: REPO_A },
      ],
      message: 'Rescoped 2, skipped 1.',
      marks: ['r-dup1'],
    },
    { name: 'rescope to where every rule is already', keys: keys('2 space J g home enter'), ops: [], message: 'Every marked rule is global already.', marks: ['r-cand', 'r-dormant'] },
    { name: 'retire declined changes nothing', keys: keys('2 space J x n'), ops: [], message: 'Rules not retired.', marks: ['r-cand', 'r-dormant'] },
    { name: 'retire cancelled changes nothing', keys: keys('2 space J x esc'), ops: [], message: '', marks: ['r-cand', 'r-dormant'] },
    { name: 'an action that fits no mark says so', keys: keys('2 j j j j j j space a'), ops: [], message: 'Accept fits none of the 1 marked.', marks: ['r-imported'] },
  ]
  for (const tc of cases) {
    test(tc.name, () => {
      const inventory = tc.inventory ?? fixture()
      const started = press(inventory, tc.keys)
      expect(started.op).toBeNull()
      const { view, ops } = batched(started.view, inventory, tc.refusals)
      expect(ops).toEqual(tc.ops)
      expect(view.message).toBe(tc.message)
      expect(view.marks[view.tab]).toEqual(tc.marks)
      expect(view.batch).toBeNull()
      expect(view.form).toBeNull()
      expect(view.mode).toBe('browse')
    })
  }

  test('the Packs tab opens after a batch', () => {
    const inventory = packFixture()
    const { view } = batched(press(inventory, keys('1 space shift+end i')).view, inventory)
    expect(shown(linesOf(press(inventory, keys('3'), view).view, inventory, 100, 30))).toContain('[Packs 3]')
  })

  test('a marked merge takes the rules it can merge and clears the marks', () => {
    const { view, op } = press(fixture(), keys('2 space J j j j j j space m enter enter enter up enter'))
    expect(op).toEqual({ type: 'merge', into: 'r-cand', from: ['r-dormant'] })
    expect(view.marks.rules).toEqual([])
  })

  test('a merge needs two rules it can merge', () => {
    expect(press(fixture(), keys('2 space m')).view.message).toBe('A merge needs at least two rules; mark them with space.')
    expect(press(fixture(), keys('2 space j j j j j j space m')).view.message).toBe('Only 1 of the 2 marked can be merged; pack rules and retired rules cannot.')
  })
})

describe('one confirmation or chooser for a batch', () => {
  const cases: { name: string; keys: string[]; want: string[] }[] = [
    { name: 'retire names the count', keys: keys('2 space J x'), want: [' Retire 2 marked', ' Retire 2 marked rules?', ' · Directive of r-cand', ' · Directive of r-dormant', ' ▸ No'] },
    { name: 'retire names what it skips', keys: keys('2 space shift+end x'), want: [' Retire 8 marked', ' Retire 8 of the 9 marked rules? The others cannot be'] },
    { name: 'rescope opens one chooser', keys: keys('2 space J g'), want: [' Rescope 2 marked · which scope?', ' ▸ global', '   milo', '   orion'] },
  ]
  for (const tc of cases) {
    test(tc.name, () => {
      const inventory = fixture()
      const { view, op } = press(inventory, tc.keys)
      expect(op).toBeNull()
      const lines = linesOf(view, inventory, 60, 30).map(line => line.text)
      for (const want of tc.want) expect(lines).toContain(want)
    })
  }
})

describe('actions that work on one item at a time', () => {
  const cases: [string, string][] = [
    ['1 j space k c', 'Keep selected works on one item at a time; esc clears the marks.'],
    ['1 space j m', 'Merge works on one item at a time; esc clears the marks.'],
    ['1 space j j n', 'New rule works on one item at a time; esc clears the marks.'],
    ['2 space e', 'Edit directive works on one item at a time; esc clears the marks.'],
    ['2 space s', 'Surfaces works on one item at a time; esc clears the marks.'],
    ['2 space E', 'Example works on one item at a time; esc clears the marks.'],
  ]
  for (const [sequence, message] of cases) {
    test(sequence, () => {
      const { view, op } = press(fixture(), keys(sequence))
      expect(op).toBeNull()
      expect(view.form).toBeNull()
      expect(view.message).toBe(message)
    })
  }
})

describe('a batch under way', () => {
  test('shows its progress, ignores every key but esc, and esc stops it after the item running', () => {
    const inventory = fixture()
    const started = press(inventory, keys('2 space J J J p')).view
    const first = nextBatchItem(started)
    expect(first.item?.op).toEqual({ type: 'pin', id: 'r-cand' })
    expect(first.view.message).toBe('Pinning 1 of 3…')
    expect(linesOf(first.view, inventory, 48, 30).at(-1)?.text).toBe(' Pinning 1 of 3…  ctrl+g stop')
    for (const key of keys('q a enter j space J shift+down 1 ? r')) {
      expect(reduceKey(first.view, inventory, key)).toEqual({ view: first.view, op: null })
    }
    const stopping = reduceKey(first.view, inventory, 'esc').view
    expect(stopping.message).toBe('Stopping after this item…')
    const last = nextBatchItem(batchItemDone(stopping, ''))
    expect(last.item).toBeNull()
    const finished = batchFinished(reconcile(last.view, inventory))
    expect(finished.message).toBe('Stopped. Pinned 1, skipped 1.')
    expect(finished.marks.rules).toEqual(['r-active', 'r-core', 'r-dormant'])
  })
})

describe('the actions menu with marks', () => {
  const labelsOf = (sequence: string[]) => {
    const inventory = fixture()
    return menuItems(press(inventory, sequence).view, inventory).items.map(item => item.label)
  }

  test('the rules: each action with the count it fits, then Clear marks, then the tab', () => {
    expect(labelsOf(keys('2 space j space'))).toEqual([
      'Accept 2 marked',
      'Rescope 2 marked',
      'Pin 2 marked',
      'Retire 2 marked',
      'Merge 2 marked',
      'Clear marks',
      'New rule',
      'Polish: all scopes',
      'Status: live',
      'Scope: all',
      'Surface: all',
      'Search',
      'Reload',
      'Help',
    ])
  })

  test('the suggestions', () => {
    expect(labelsOf(keys('1 j j space j space'))).toEqual(['Ignore 1 marked', 'Accept 1 marked', 'Retire 1 marked', 'Ask Claude 2 marked', 'Clear marks', 'Reload', 'Help'])
  })

  test('pin reads unpin when every rule it can change is pinned', () => {
    expect(labelsOf(keys('2 j j j space'))[0]).toBe('Rescope 1 marked')
    expect(labelsOf(keys('2 j j j space'))).toContain('Unpin 1 marked')
  })
})

describe('asking Claude about marked items', () => {
  test('A with marks asks about every marked item in list order', () => {
    expect(press(fixture(), keys('1 end space k k space A')).op).toEqual({ type: 'ask', keys: ['duplicate:1', 'stale_candidate:1'] })
  })

  test('the prompt names every marked item and its rules, and asks for no change', () => {
    const prompt = askPromptOf(fixture(), 'duplicate:1', 'observation:1', 'stale_candidate:1')
    for (const want of ['duplicate:1', 'observation:1', 'stale_candidate:1', 'r-dup1', 'r-dup2', 'r-cand', '"tabs"']) expect(prompt).toContain(want)
    expect(prompt).toContain('3 suggestions')
    expect(prompt.endsWith('Do not run hunkyard preferences commands that change rules; I will apply your recommendation in the Yard pane.')).toBe(true)
  })

  test('one key gives the single-item prompt, and gone keys are left out', () => {
    const one = askPromptOf(fixture(), 'duplicate:1')
    expect(one.startsWith('Preference Yard suggestion duplicate:1 (DUPLICATE).')).toBe(true)
    expect(askPromptOf(fixture(), 'duplicate:1', 'conflict:gone')).toBe(one)
    expect(askPromptOf(fixture(), 'conflict:gone')).toBe('')
  })
})
