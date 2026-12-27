import type { On } from 'claude-code'
import { describe, expect, test } from 'claude-code/testing'

import { START_GRACE_MS, bandOf, parseSchedule, settled, startReplyOf, tailOf, withStarted } from '../hooks/schedule'
import type { JobTiming, RunNow, Schedule } from '../types'
import { QUIET, SESSION, TURN, type Reply, statusOf, textOf, verbs, world } from './harness'

const IN_9H: JobTiming = { state: 'scheduled', next: 'in 9h', at: '2026-12-06T00:00:00Z' }
const POLISH_LATER: JobTiming = { state: 'scheduled', next: 'in 2d', at: '2026-12-07T12:00:00Z' }
const OFF: JobTiming = { state: 'off', next: 'off' }
const IDLE: JobTiming = { state: 'idle', next: 'idle' }

const WAITING: Schedule = { pending: 4, maintenance: IN_9H, polish: POLISH_LATER }
const NOTHING_TO_DO: Schedule = { pending: 0, maintenance: IDLE, polish: POLISH_LATER }

describe('parseSchedule', () => {
  test('reads the schedule of status --json', () => {
    expect(parseSchedule(JSON.stringify({ status: 'ok', schedule: WAITING }))).toEqual(WAITING)
  })

  const refused: [string, string][] = [
    ['not JSON', 'nope'],
    ['no schedule', '{"status":"ok"}'],
    ['an unknown state', JSON.stringify({ schedule: { ...WAITING, polish: { state: 'later', next: 'x' } } })],
    ['no pending count', JSON.stringify({ schedule: { maintenance: IN_9H, polish: POLISH_LATER } })],
  ]
  for (const [name, stdout] of refused) {
    test(`refuses ${name}`, () => {
      expect(parseSchedule(stdout)).toBeNull()
    })
  }
})

describe('tailOf', () => {
  const cases: [string, Schedule | null, string][] = [
    ['before the first read', null, ''],
    ['both waiting', WAITING, 'maint in 9h · polish in 2d'],
    ['idle maintenance', NOTHING_TO_DO, 'polish in 2d'],
    ['nothing on', QUIET, ''],
    ['a failed maintenance run', { ...WAITING, maintenance: { state: 'due', next: 'due now', failed: 'auth_failed' } }, 'maint failed · polish in 2d'],
    ['an offline maintenance run', { ...WAITING, maintenance: { state: 'due', next: 'due now', failed: 'offline' } }, 'maint retrying · polish in 2d'],
    ['a polish run the machine slept through', { ...WAITING, polish: { state: 'due', next: 'due now', failed: 'suspended' } }, 'maint in 9h · polish retrying'],
    ['polish running', { ...WAITING, polish: { state: 'running', next: 'running', failed: 'timeout' } }, 'maint in 9h · polish running'],
  ]
  for (const [name, schedule, tail] of cases) {
    test(name, () => {
      expect(tailOf(schedule)).toBe(tail)
    })
  }
})

describe('bandOf', () => {
  const cases: [string, Schedule | null, ReturnType<typeof bandOf>][] = [
    ['before the first read', null, null],
    ['no maintenance host', { ...WAITING, maintenance: OFF }, null],
    ['nothing to act on', NOTHING_TO_DO, null],
    ['observations pending', WAITING, { text: '4 observations pending · maint in 9h · polish in 2d', running: null }],
    ['one observation', { ...WAITING, pending: 1 }, { text: '1 observation pending · maint in 9h · polish in 2d', running: null }],
    ['polish due', { ...NOTHING_TO_DO, polish: { state: 'due', next: 'due now' } }, { text: 'polish due now', running: null }],
    ['polish failed', { ...NOTHING_TO_DO, polish: { ...POLISH_LATER, failed: 'no_adviser' } }, { text: 'polish failed', running: null }],
    ['maintenance running', { ...NOTHING_TO_DO, maintenance: { state: 'running', next: 'running' } }, { text: 'maint running · polish in 2d', running: 'maintenance' }],
  ]
  for (const [name, schedule, band] of cases) {
    test(name, () => {
      expect(bandOf(schedule)).toEqual(band)
    })
  }
})

describe('a run started from the band', () => {
  const started: RunNow = { job: 'polish', at: 1_000, isSeen: false }
  const running: Schedule = { ...WAITING, polish: { state: 'running', next: 'running' } }

  test('shows running before status does', () => {
    expect(withStarted(WAITING, started).polish).toEqual({ ...POLISH_LATER, state: 'running', next: 'running' })
    expect(withStarted(WAITING, null)).toBe(WAITING)
  })

  const cases: [string, Schedule, number, RunNow | null][] = [
    ['is seen once status shows it running', running, 2_000, { ...started, isSeen: true }],
    ['waits for status within the grace', WAITING, 1_000 + START_GRACE_MS, started],
    ['is over when status never showed it', WAITING, 1_001 + START_GRACE_MS, null],
  ]
  for (const [name, schedule, now, after] of cases) {
    test(name, () => {
      expect(settled(started, schedule, now)).toEqual(after)
    })
  }

  test('is over once a seen run stops', () => {
    expect(settled({ ...started, isSeen: true }, WAITING, 2_000)).toBeNull()
  })
})

describe('startReplyOf', () => {
  const cases: [string, string, { isStarted: boolean; message: string }][] = [
    ['started', '{"status":"started","job":"maintenance","log":"/x"}', { isStarted: true, message: 'Maintenance started in the background.' }],
    ['no host', '{"status":"disabled","job":"maintenance","reason":"no_maintenance_host"}', { isStarted: false, message: 'Set preferences_maintenance.host in ~/.hunkyard.config.json to run it.' }],
    ['already running', '{"status":"already_running","job":"maintenance"}', { isStarted: false, message: 'A maintenance or polish run is already going.' }],
    ['garbage', 'oops', { isStarted: false, message: 'Maintenance could not start.' }],
  ]
  for (const [name, stdout, reply] of cases) {
    test(name, () => {
      expect(startReplyOf('maintenance', stdout)).toEqual(reply)
    })
  }
})

const STATUS_LINE = {
  plugin: 'hunkyard-yard',
  surface: 'terminal',
  component: 'StatusLine',
  viewport: { columns: 160, rows: 40 },
} as const

const statusLine = (text: string | null) => ({ ...STATUS_LINE, props: { text, isManaged: false, isWorking: false, maxRows: 5, columns: 160 } })

const BAND = {
  plugin: 'hunkyard-yard',
  surface: 'terminal',
  component: 'AbovePrompt',
  viewport: { columns: 160, rows: 40 },
  props: {
    hasSurvey: false,
    isCollapsed: false,
    isWorking: false,
    maxRows: 10,
    bodyColumns: 120,
    scroll: { offset: 0, bodyRows: 10 },
    view: {},
  },
} as const

/** The status line text the plugin hands on, as a hook beneath it reads it. */
function statusLineText(on: On): () => string | null {
  let text: string | null = null
  on('ui.render', { component: 'StatusLine' }, ($, e, next) => {
    text = e.props.text
    return next(e)
  })
  return () => text
}

describe('the status line', () => {
  test('ends the person’s line with the dim schedule, read at session start', async ($, on) => {
    const { statusRuns, clock } = world(on, undefined, () => statusOf(WAITING))
    const text = statusLineText(on)
    await $.session.start(SESSION)
    expect(verbs(statusRuns)).toEqual(['status --json'])
    await clock.settle()
    await $.ui.mount(statusLine('main · 42%\n'))
    expect(text()).toBe('main · 42% · \x1b[2mmaint in 9h · polish in 2d\x1b[22m')
  })

  test('leaves hunkyard’s own status line, which says it already', async ($, on) => {
    world(on, undefined, () => statusOf(WAITING))
    const text = statusLineText(on)
    await $.session.start(SESSION)
    const lit = '\x1b[36m◈\x1b[39m \x1b[36mH\x1b[39munkyard: 3 rules · 4 pending · maint in 9h'
    const event = await $.ui.mount(statusLine(lit))
    expect(text()).toBe(lit)
    await event.unmount()
    await $.ui.mount(statusLine('◆ Hunkyard: 3 rules · 4 pending · maint in 9h'))
    expect(text()).toBe('◆ Hunkyard: 3 rules · 4 pending · maint in 9h')
  })

  test('reads the schedule again after each turn and on the clock', async ($, on) => {
    let schedule = QUIET
    const { statusRuns, clock } = world(on, undefined, () => statusOf(schedule))
    const text = statusLineText(on)
    await $.session.start(SESSION)
    const ui = await $.ui.mount(statusLine(null))
    expect(text()).toBeNull()

    schedule = WAITING
    await $.turn.complete(TURN)
    await ui.drawn()
    expect(text()).toBe('\x1b[2mmaint in 9h · polish in 2d\x1b[22m')

    schedule = NOTHING_TO_DO
    await clock.advance(5 * 60_000)
    expect(statusRuns).toHaveLength(3)
    await ui.drawn()
    expect(text()).toBe('\x1b[2mpolish in 2d\x1b[22m')
  })
})

describe('the band', () => {
  test('stays away when there is nothing to act on', async ($, on) => {
    const { clock } = world(on, undefined, () => statusOf(NOTHING_TO_DO))
    await $.session.start(SESSION)
    await clock.settle()
    const ui = await $.ui.mount(BAND)
    expect(await ui.find({ type: 'Button' })).toBeUndefined()
  })

  test('maintain now starts it in the background, shows it running and says when it is over', async ($, on) => {
    let schedule = WAITING
    const started: Reply = { exitCode: 0, stdout: '{"status":"started","job":"maintenance","log":"/x"}' }
    const { runs, toasts, clock } = world(on, () => started, () => statusOf(schedule))
    await $.session.start(SESSION)
    await clock.settle()
    const ui = await $.ui.mount(BAND)
    expect(textOf(await ui.drawn())).toContain('4 observations pending · maint in 9h')

    await ui.press({ key: 'band-maintain' })
    expect(verbs(runs)).toEqual(['maintain --auto --background --json'])
    expect(toasts).toEqual(['Maintenance started in the background.'])
    expect(textOf(await ui.drawn())).toContain('maintenance running…')
    expect(await ui.find({ type: 'Button' })).toBeUndefined()

    schedule = { ...WAITING, maintenance: { state: 'running', next: 'running' } }
    await clock.advance(10_000)
    expect(textOf(await ui.drawn())).toContain('maintenance running…')

    schedule = { ...NOTHING_TO_DO, maintenance: IDLE }
    await clock.advance(10_000)
    expect(toasts.at(-1)).toBe('Maintenance finished.')
    expect(await ui.find({ type: 'Button' })).toBeUndefined()
  })

  test('polish now asks for polish, and a refusal is toasted without a run', async ($, on) => {
    const refused: Reply = { exitCode: 0, stdout: '{"status":"already_running","job":"polish"}' }
    const { runs, toasts, clock } = world(on, () => refused, () => statusOf(WAITING))
    await $.session.start(SESSION)
    await clock.settle()
    const ui = await $.ui.mount(BAND)
    await ui.press({ key: 'band-polish' })
    expect(verbs(runs)).toEqual(['maintain --auto --background --polish-now --json'])
    expect(toasts).toEqual(['A maintenance or polish run is already going.'])
    expect(textOf(await ui.drawn())).not.toContain('running…')
  })
})
