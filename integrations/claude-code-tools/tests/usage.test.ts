import type { On, SessionUsage } from 'claude-code'
import { describe, expect, mock, test } from 'claude-code/testing'

const OPTIONS = { options: { switchesFile: '/tools.json', signalDir: '/signals', hunkyardBin: '/bin/hunkyard' } }
const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const
const PROMPT = { prompt: 'x', session_id: 's' }
const FIGURES = 'context 42%  5h 61%  week 18%  $3.20'
const UPDATE = 'Hunkyard v9.0.0 is available · /hunkyard tools'

type Usage = Pick<SessionUsage, 'context' | 'rateLimits' | 'cost'>

const usageOf = (context?: number, fiveHour?: number, week?: number, usd?: number): Usage => ({
  context: { window: 200_000, percent: context },
  rateLimits: [
    ...(fiveHour === undefined ? [] : [{ kind: 'five_hour', percentUsed: fiveHour }]),
    ...(week === undefined ? [] : [{ kind: 'seven_day', percentUsed: week }]),
  ],
  cost: usd === undefined ? undefined : { usd },
})

const ALL = usageOf(42, 61, 18, 3.2)

const statusLine = (text: string | null, columns = 160, maxRows = 5) =>
  ({
    plugin: 'hunkyard-tools',
    surface: 'terminal',
    component: 'StatusLine',
    viewport: { columns, rows: 40 },
    props: { text, isManaged: false, isWorking: false, maxRows, columns },
  }) as const

const plain = (text: string | null) => (text ?? '').replace(/\x1b\[[0-9;]*m/g, '')

function world(on: On, usage: Usage, { isOn = true, options = {}, update = '', signal = '', schedule = {}, padding = 0 } = {}) {
  const state = { usage, isOn, drawn: null as string | null, usageReads: 0 }
  const clock = mock.clock(on, { now: 10_000 })
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('session.measure', ($, e) => ({ changed: e.changed }))
  on('session.usage', () => {
    state.usageReads += 1
    return { value: { startedAt: 0, ...state.usage } }
  })
  on('settings.read', () => ({ value: { statusLine: { type: 'command', command: 'x', padding } } }))
  on('classic.UserPromptSubmit', () => ({}))
  on('classic.SessionStart', () => ({}))
  on('fs.read', ($, e) => {
    if (e.path === '/tools.json') return { value: JSON.stringify({ format: 1, claude: { usage: state.isOn }, options }) }
    if (e.path === '/signals/s.json' && signal) return { value: signal }
    throw new Error('ENOENT')
  })
  on('env.set', () => ({ value: {} }))
  on('command.list', () => ({ value: [] }))
  on('command.register', ($, e) => ({ value: { command: e.name } }))
  on('process.run', ($, e) => {
    const reply = e.argv.includes('_update-check') ? { available: update, packs: [] } : schedule
    return { value: { exitCode: 0, stdout: JSON.stringify(reply), stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }
  })
  on('ui.render', { component: 'StatusLine' }, ($, e, next) => {
    state.drawn = e.props.text
    return next(e)
  })
  return { state, clock }
}

describe('the figures', () => {
  const cases: [string, Usage, string][] = [
    ['are all there', ALL, `main  ${FIGURES}`],
    ['leave out the limits of a plan without them', usageOf(42, undefined, undefined, 3.2), 'main  context 42%  $3.20'],
    ['leave out a missing cost', usageOf(42, 61, 18), 'main  context 42%  5h 61%  week 18%'],
    ['leave out the context after a compaction', usageOf(undefined, 61, 18, 3.2), 'main  5h 61%  week 18%  $3.20'],
    ['are absent before the first reply', usageOf(undefined, undefined, undefined, 0), 'main'],
  ]
  for (const [name, usage, line] of cases) {
    test(name, OPTIONS, async ($, on) => {
      const { state } = world(on, usage)
      await $.session.start(SESSION)
      await $.ui.mount(statusLine('main'))
      expect(plain(state.drawn)).toBe(line)
    })
  }

  test('leave out what the user turned off', OPTIONS, async ($, on) => {
    const { state } = world(on, ALL, { options: { 'usage.five-hours': 'off', 'usage.cost': 'off', 'usage.week': 7 } })
    await $.session.start(SESSION)
    await $.ui.mount(statusLine('main'))
    expect(plain(state.drawn)).toBe('main  context 42%  week 18%')
  })

  test('leave out what the status line shows already', OPTIONS, async ($, on) => {
    const { state } = world(on, ALL, { options: { 'statusline.items': 'context, hunkyard, cost' } })
    await $.session.start(SESSION)
    await $.ui.mount(statusLine('main'))
    expect(plain(state.drawn)).toBe('main  5h 61%  week 18%')
  })

  test('change colour where the user says', OPTIONS, async ($, on) => {
    const { state } = world(on, usageOf(42, 61), { options: { 'statusline.amber': '40', 'statusline.red': '60' } })
    await $.session.start(SESSION)
    await $.ui.mount(statusLine('main'))
    expect(state.drawn).toContain('\x1b[33mcontext 42%\x1b[39m  \x1b[31m5h 61%\x1b[39m')
  })

  test('turn amber at 75% and red at 90%, and the cost never does', OPTIONS, async ($, on) => {
    const { state } = world(on, usageOf(74, 74.5, 90, 950))
    await $.session.start(SESSION)
    await $.ui.mount(statusLine('main'))
    expect(state.drawn).toContain('  context 74%  \x1b[33m5h 75%\x1b[39m  \x1b[31mweek 90%\x1b[39m  $950.00')
  })

  test('stand alone without a status command', OPTIONS, async ($, on) => {
    const { state } = world(on, ALL)
    await $.session.start(SESSION)
    await $.ui.mount(statusLine(null))
    expect(state.drawn).toBe(FIGURES)
  })

  test('follow session.measure and are read once', OPTIONS, async ($, on) => {
    const { state } = world(on, usageOf())
    await $.session.start(SESSION)
    const ui = await $.ui.mount(statusLine('main'))
    expect(state.drawn).toBe('main')
    await $.session.measure({ ...ALL, changed: ['context', 'rateLimits', 'cost'] })
    await ui.redraw()
    expect(plain(state.drawn)).toBe(`main  ${FIGURES}`)
    expect(state.usageReads).toBe(1)
  })

  test('start over with /clear', OPTIONS, async ($, on) => {
    const { state } = world(on, ALL)
    await $.session.start(SESSION)
    const ui = await $.ui.mount(statusLine('main'))
    state.usage = usageOf(undefined, 61, 18, 0)
    await $.classic.SessionStart({ source: 'clear', session_id: 's' })
    await ui.redraw()
    expect(plain(state.drawn)).toBe('main  5h 61%  week 18%')
  })
})

describe('a narrow terminal', () => {
  const user = '\x1b[36m主\x1b[0m ⚠️ \x1b]8;;https://example.com\x1b\\main\x1b]8;;\x1b\\'
  const userColumns = 10
  const cases: [string, number, string][] = [
    ['fits exactly', 38, `  ${FIGURES}`],
    ['drops the cost', 37, '  context 42%  5h 61%  week 18%'],
    ['drops the week', 30, '  context 42%  5h 61%'],
    ['drops the five hours', 20, '  context 42%'],
    ['drops everything', 12, ''],
  ]
  for (const [name, room, figures] of cases) {
    test(name, OPTIONS, async ($, on) => {
      const { state } = world(on, ALL)
      await $.session.start(SESSION)
      await $.ui.mount(statusLine(user, userColumns + room))
      expect(state.drawn).toBe(figures ? `${user}\x1b[0m${figures}` : user)
    })
  }

  test('counts the padding of the status line setting on both sides', OPTIONS, async ($, on) => {
    const { state } = world(on, ALL, { padding: 4 })
    await $.session.start(SESSION)
    const ui = await $.ui.mount(statusLine('main', 50))
    expect(plain(state.drawn)).toBe(`main  ${FIGURES}`)
    await ui.redraw({ ...statusLine('main', 49).props })
    expect(plain(state.drawn)).toBe('main  context 42%  5h 61%  week 18%')
  })

  test('measures only the last of several lines', OPTIONS, async ($, on) => {
    const { state } = world(on, ALL)
    await $.session.start(SESSION)
    const ui = await $.ui.mount(statusLine(`${'x'.repeat(60)}\nmain\n`, 60))
    expect(plain(state.drawn)).toBe(`${'x'.repeat(60)}\nmain  ${FIGURES}`)
    await ui.redraw({ ...statusLine(`main\n${'x'.repeat(60)}`, 60).props })
    expect(state.drawn).toBe(`main\n${'x'.repeat(60)}`)
  })

  test('leaves lines alone that Claude Code would cut once they change', OPTIONS, async ($, on) => {
    const { state } = world(on, ALL)
    await $.session.start(SESSION)
    await $.ui.mount(statusLine('one\ntwo', 160, 1))
    expect(state.drawn).toBe('one\ntwo')
  })
})

describe('the switch', () => {
  test('works in both directions from the next prompt', OPTIONS, async ($, on) => {
    const { state } = world(on, ALL, { isOn: false })
    await $.session.start(SESSION)
    const ui = await $.ui.mount(statusLine('main'))
    expect(state.drawn).toBe('main')
    state.isOn = true
    await $.classic.UserPromptSubmit(PROMPT)
    await ui.redraw()
    expect(plain(state.drawn)).toBe(`main  ${FIGURES}`)
    state.isOn = false
    await $.classic.UserPromptSubmit(PROMPT)
    await ui.redraw()
    expect(state.drawn).toBe('main')
  })
})

describe('beside the other status line tools', () => {
  const HUNKYARD = '◆ Hunkyard: 12 rules · 9 pending · maint in 8h'

  test('stays last while a correction plays, settles and the figures change', OPTIONS, async ($, on) => {
    const { state, clock } = world(on, ALL, { update: 'v9.0.0', signal: JSON.stringify({ at: 9_990, motion: 'tick' }) })
    await $.session.start(SESSION)
    const ui = await $.ui.mount(statusLine(HUNKYARD))
    expect(plain(state.drawn)).toBe(`${HUNKYARD} · ${UPDATE}  ${FIGURES}`)

    await $.classic.UserPromptSubmit(PROMPT)
    await clock.advance(200)
    await ui.redraw()
    expect(plain(state.drawn)).toBe(`${HUNKYARD.replace('9 pending', '▴ pending')} · ${UPDATE}  ${FIGURES}`)

    await $.session.measure({ ...usageOf(50, 62, 18, 4), changed: ['context', 'rateLimits', 'cost'] })
    await clock.advance(750)
    await ui.redraw()
    const settled = `${HUNKYARD.replace('9 pending', '10 pending')} · ${UPDATE}`
    expect(plain(state.drawn)).toBe(`${settled}  context 50%  5h 62%  week 18%  $4.00`)

    await $.session.measure({ ...usageOf(55, 63, 18, 5), changed: ['context', 'rateLimits', 'cost'] })
    await ui.redraw()
    expect(plain(state.drawn)).toBe(`${settled}  context 55%  5h 63%  week 18%  $5.00`)
  })

  test('counts the update notice and the schedule of the Yard as part of the line', OPTIONS, async ($, on) => {
    const scheduled = { state: 'scheduled', next: 'in 9h', at: '2026-12-06T00:00:00Z' }
    const { state } = world(on, ALL, { update: 'v9.0.0', schedule: { schedule: { pending: 0, maintenance: scheduled, polish: { state: 'off', next: 'off' } } } })
    await $.session.start(SESSION)
    const others = `main · ${UPDATE} · maint in 9h`
    const ui = await $.ui.mount(statusLine('main'))
    expect(plain(state.drawn)).toBe(`${others}  ${FIGURES}`)
    await ui.redraw({ ...statusLine('main', others.length + 13).props })
    expect(plain(state.drawn)).toBe(`${others}  context 42%`)
  })

  test('have no schedule of the Yard beside them once the user removed Hunkyard from the line', OPTIONS, async ($, on) => {
    const scheduled = { state: 'scheduled', next: 'in 9h', at: '2026-12-06T00:00:00Z' }
    const { state } = world(on, ALL, { options: { 'statusline.items': 'model' }, schedule: { schedule: { pending: 0, maintenance: scheduled, polish: { state: 'off', next: 'off' } } } })
    await $.session.start(SESSION)
    await $.ui.mount(statusLine('main'))
    expect(plain(state.drawn)).toBe(`main  ${FIGURES}`)
  })
})
