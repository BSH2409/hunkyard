import type { Mounted as MountedPane } from 'claude-code/testing'
import { describe, expect, test } from 'claude-code/testing'

import { initialView } from '../hooks/model'
import { DONE, LISTED, MOUNT, type Reply, SESSION, ackSeqOf, press, textOf, verbs, world, yard } from './harness'

type Mounted = { drawn: (scope?: { in?: string }) => Promise<unknown> }

/** The Yard pane as the tests mount it. */
type Pane = MountedPane<'terminal', 'Pane'>

/** The pane's text with each run of whitespace as one space, so a sentence the footer wraps reads whole. */
const drawnText = async (ui: Mounted) => textOf(await ui.drawn({ in: 'yard' })).replace(/\s+/g, ' ')

const ticks = async (count: number) => {
  for (let tick = 0; tick < count; tick++) await Promise.resolve()
}

/**
 * Waits until the hooks module acknowledges an input the client posted
 * after before: a client posts once a frame, so a press made while an item
 * runs must land before that item ends.
 */
async function acknowledged(ui: Mounted, before: unknown) {
  for (let turn = 0; turn < 200 && (await ackSeqOf(ui)) === before; turn++) await ticks(20)
}

/** The pane once the batch under way has ended: its footer no longer offers to stop it. */
async function settled(ui: Mounted): Promise<string> {
  for (let turn = 0; turn < 200; turn++) {
    const text = await drawnText(ui)
    if (!text.includes('ctrl+g stop')) return text
    await ticks(20)
  }
  throw new Error('the batch did not end')
}

const REFUSAL = 'Rule rule_cand is no longer a candidate.'
const REJECTED: Reply = { exitCode: 3, stdout: JSON.stringify({ status: 'rejected', error_code: 'not_candidate', error: REFUSAL, rule_id: 'rule_cand' }) }

// The Rules tab lists rule_cand (candidate), rule_dup1 (active) and
// rule_dup2 (candidate): accept fits the first and the last.
describe('a batch in the pane', () => {
  test('runs one command per item in order, shows its progress between them, and reloads once at the end', async ($, on) => {
    let ui!: Pane
    const progress: string[] = []
    const { runs, toasts } = world(on, async argv => {
      if (argv[2] === 'accept') progress.push(await drawnText(ui))
      return argv[2] === 'list' ? LISTED : DONE
    })
    await $.session.start(SESSION)
    await $.command.run(yard())
    ui = await $.ui.mount(MOUNT)
    await press(ui, '2', ' ', 'shift+end', 'a')
    const after = await settled(ui)
    expect(verbs(runs)).toEqual(['list --json', 'accept rule_cand --json', 'accept rule_dup2 --json', 'list --json'])
    expect(progress).toHaveLength(2)
    expect(progress[0]).toContain(' Accepting 1 of 2… ctrl+g stop stop')
    expect(progress[1]).toContain(' Accepting 2 of 2… ctrl+g stop stop')
    expect(progress.some(text => text.includes('clear marks') || text.includes('enter actions'))).toBe(false)
    expect(after).toContain(' Accepted 2, skipped 1.')
    // The skipped rule keeps its mark.
    expect(after).toMatch(/─ 1 marked ─/)
    expect(after).toContain('clear marks')
    expect(toasts).toEqual([])
  })

  test('the stop button stops it after the item running; other keys meanwhile do nothing', async ($, on) => {
    let ui!: Pane
    const { runs } = world(on, async argv => {
      if (argv[2] === 'accept' && argv[3] === 'rule_cand') {
        void press(ui, 'x', 'q', 'r')
        const before = await ackSeqOf(ui)
        expect(await drawnText(ui)).toContain('stop')
        void ui.press({ key: 'esc' })
        await acknowledged(ui, before)
      }
      return argv[2] === 'list' ? LISTED : DONE
    })
    await $.session.start(SESSION)
    await $.command.run(yard())
    ui = await $.ui.mount(MOUNT)
    await press(ui, '2', ' ', 'shift+end', 'a')
    const after = await settled(ui)
    expect(verbs(runs)).toEqual(['list --json', 'accept rule_cand --json', 'list --json'])
    expect(after).toContain(' Stopped. Accepted 1, skipped 1.')
    expect(after).toMatch(/─ 2 marked ─/)
    expect(after).not.toContain('Retire')
  })

  test('ctrl+g stops it too', async ($, on) => {
    let ui!: Pane
    const { runs } = world(on, async argv => {
      if (argv[2] === 'accept' && argv[3] === 'rule_cand') {
        const before = await ackSeqOf(ui)
        void ui.key({ key: 'g', ctrl: true, in: 'yard' })
        await acknowledged(ui, before)
      }
      return argv[2] === 'list' ? LISTED : DONE
    })
    await $.session.start(SESSION)
    await $.command.run(yard())
    ui = await $.ui.mount(MOUNT)
    await press(ui, '2', ' ', 'shift+end', 'a')
    expect(await settled(ui)).toContain(' Stopped. Accepted 1, skipped 1.')
    expect(verbs(runs)).toEqual(['list --json', 'accept rule_cand --json', 'list --json'])
  })

  test('a refused item is counted, does not stop the rest, and toasts nothing', async ($, on) => {
    const { runs, toasts } = world(on, argv => (argv[2] === 'list' ? LISTED : argv[3] === 'rule_cand' ? REJECTED : DONE))
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, '2', ' ', 'shift+end', 'a')
    const after = await settled(ui)
    expect(verbs(runs)).toEqual(['list --json', 'accept rule_cand --json', 'accept rule_dup2 --json', 'list --json'])
    expect(after).toContain(' Accepted 1, skipped 1; 1 refused: Rule rule_cand is no longer a')
    expect(toasts).toEqual([])
  })

  test('a hunkyard that cannot start stops the batch with one toast', async ($, on) => {
    const { runs, toasts } = world(on, argv => (argv[2] === 'list' ? LISTED : 'missing'))
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, '2', ' ', 'shift+end', 'a')
    const after = await settled(ui)
    expect(verbs(runs)).toEqual(['list --json', 'accept rule_cand --json', 'list --json'])
    expect(toasts).toEqual(["hunkyard CLI not found (set hunkyardBin in the plugin's options)"])
    expect(after).toContain(' Stopped. Accepted 0, skipped 1; 1 refused: hunkyard CLI not found')
  })

  test('retire asks once, then retires each rule', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, '2', ' ', 'shift+end', 'x')
    expect(await drawnText(ui)).toContain('Retire 3 marked rules?')
    expect(runs).toHaveLength(1)
    await press(ui, 'y')
    expect(await settled(ui)).toContain(' Retired 3.')
    expect(verbs(runs)).toEqual(['list --json', 'retire rule_cand --json', 'retire rule_dup1 --json', 'retire rule_dup2 --json', 'list --json'])
  })
})

describe('a batch a reload of the module cut short', () => {
  test('runs on when /yard opens the pane', async ($, on) => {
    // The view the module stored before the reload: one item run, one to go.
    // These hooks stand for the host's state under the view's key.
    const view = {
      ...initialView(),
      tab: 'rules' as const,
      marks: { suggestions: [], rules: ['rule_cand', 'rule_dup2'], packs: [] },
      message: 'Accepting 1 of 2…',
      batch: {
        doing: 'Accepting %d of %d…',
        done: 'Accepted %d',
        items: [{ id: 'rule_dup2', op: { type: 'accept' as const, id: 'rule_dup2' } }],
        current: 'rule_cand',
        total: 2,
        skipped: 0,
        applied: 1,
        refused: 0,
        refusal: '',
        handled: ['rule_cand'],
        stopping: false,
      },
    }
    let stored: { value: unknown; version: number } = { value: { shape: 'view-5', value: view }, version: 1 }
    on('state.get', ($, e, next) => (e.key === 'view' ? { value: stored } : next(e)))
    on('state.set', ($, e, next) => {
      if (e.key !== 'view') return next(e)
      if (e.ifVersion !== undefined && e.ifVersion !== stored.version) return { value: { isSet: false, version: stored.version } }
      stored = { value: e.value, version: stored.version + 1 }
      return { value: { isSet: true, version: stored.version } }
    })
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    expect(await settled(ui)).toContain(' Accepted 2.')
    expect(verbs(runs)).toEqual(['list --json', 'accept rule_dup2 --json', 'list --json'])
  })
})

describe('marks in the pane', () => {
  test('the clear marks button clears the marks', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    expect(await ui.find({ type: 'Button', in: 'yard' })).toBeUndefined()
    await press(ui, ' ', 'j', ' ')
    expect(await drawnText(ui)).toMatch(/─ 2 marked ─/)
    expect((await ui.find({ type: 'Button', in: 'yard' }))?.props.label).toBe('clear marks')
    await ui.press({ key: 'esc' })
    expect(await drawnText(ui)).not.toContain('marked')
    expect(await ui.find({ type: 'Button', in: 'yard' })).toBeUndefined()
  })

  test('shifted arrows and page keys from the host mark a run', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await ui.key({ key: '2', in: 'yard' })
    await ui.key({ key: 'down', shift: true, in: 'yard' })
    await ui.key({ key: 'down', shift: true, in: 'yard' })
    expect(await drawnText(ui)).toMatch(/─ 3 marked ─/)
    await ui.key({ key: 'up', shift: true, in: 'yard' })
    expect(await drawnText(ui)).toMatch(/─ 2 marked ─/)
    await ui.key({ key: 'home', in: 'yard' })
    await ui.key({ key: 'pagedown', shift: true, in: 'yard' })
    expect(await drawnText(ui)).toMatch(/─ 3 marked ─/)
    // Shift on a printable key is the key itself: J marks down as shift+down does.
    await ui.key({ key: 'g', ctrl: true, in: 'yard' })
    expect(await drawnText(ui)).not.toContain('marked')
    await ui.key({ key: 'home', in: 'yard' })
    await ui.key({ key: 'J', shift: true, in: 'yard' })
    expect(await drawnText(ui)).toMatch(/─ 2 marked ─/)
  })

  test('A with marks asks Claude about every marked item in one prompt', async ($, on) => {
    const { runs, toasts, submitted } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, ' ', 'J', 'A')
    expect(submitted).toHaveLength(1)
    for (const want of ['duplicate:1', 'stale_candidate:1', 'rule_dup1', 'rule_dup2', 'rule_cand']) expect(submitted[0]).toContain(want)
    expect(submitted[0]).toContain('Do not run hunkyard preferences commands that change rules; I will apply your recommendation in the Yard pane.')
    expect(toasts).toEqual(['Asked Claude about these 2 suggestions.'])
    expect(runs).toHaveLength(1)
  })
})
