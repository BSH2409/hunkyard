import type { On } from 'claude-code'
import { type Engine, describe, expect, mock, test } from 'claude-code/testing'

import { FRAMES, colourOf, frameOf, parseSignal, settledOf } from '../hooks/animation'

const PLAIN = '◆ Hunkyard: 12 rules · 9 pending · maint in 8h'
const LINE = `\x1b[96mmodel\x1b[0m │ ${PLAIN}`
const CYAN = colourOf('cyan')
const SESSION = 'abc-123'
const OPTIONS = { options: { signalDir: '/signals', switchesFile: '/tools.json' } }

const plain = (text: string | null) => (text ?? '').replace(/\x1b\[[0-9;]*m/g, '')

describe('the frames', () => {
  test('leave the text as it is, except for the number that ticks', () => {
    for (let frame = 0; frame < FRAMES; frame += 1) {
      expect(plain(frameOf(LINE, 'sweep', frame, CYAN))).toBe(plain(LINE))
      expect(plain(frameOf(LINE, 'flash', frame, CYAN))).toBe(plain(LINE))
      expect(frameOf(LINE, 'sweep', frame, CYAN).startsWith('\x1b[96mmodel\x1b[0m │ ')).toBe(true)
    }
    expect(plain(frameOf(PLAIN, 'tick', 0, CYAN))).toContain('9 pending')
    expect(plain(frameOf(PLAIN, 'tick', 2, CYAN))).toContain('▴ pending')
    expect(plain(frameOf(PLAIN, 'tick', 5, CYAN))).toContain('10 pending')
    expect(settledOf(PLAIN, 'tick')).toBe(PLAIN.replace('9 pending', '10 pending'))
  })

  test('go back to the colour the line has there', () => {
    for (const own of ['32', '38;5;114', '38;2;140;207;126']) {
      const line = `\x1b[1;${own}m\x1b[48;5;39m${PLAIN}\x1b[22;39m`
      for (const motion of ['sweep', 'tick', 'flash'] as const) {
        const drawn = frameOf(line, motion, 4, CYAN)
        expect(drawn).toContain(`\x1b[${own}m`)
        expect(drawn.slice(0, drawn.lastIndexOf('\x1b'))).not.toContain('\x1b[39m')
      }
    }
    expect(frameOf(LINE, 'flash', 4, CYAN).endsWith('\x1b[39m')).toBe(true)
  })

  test('leave a line without Hunkyard alone', () => {
    expect(frameOf('main · 42%', 'flash', 0, CYAN)).toBe('main · 42%')
  })

  test('come only from a whole signal', () => {
    expect(parseSignal('{"at":5,"motion":"tick"}')).toEqual({ at: 5, motion: 'tick' })
    for (const text of ['', '{', 'null', '{"at":5}', '{"at":"5","motion":"tick"}', '{"at":5,"motion":"toString"}']) {
      expect(parseSignal(text)).toBe(null)
    }
  })
})

const statusLine = (text: string) =>
  ({
    plugin: 'hunkyard-tools',
    surface: 'terminal',
    component: 'StatusLine',
    viewport: { columns: 160, rows: 40 },
    props: { text, isManaged: false, isWorking: false, maxRows: 5, columns: 160 },
  }) as const

function world(on: On, signals: Record<string, string>) {
  const clock = mock.clock(on, { now: 10_000 })
  let drawn: string | null = null
  on('fs.read', ($, e) => {
    const text = signals[e.path]
    if (text === undefined) throw new Error('ENOENT')
    return { value: text }
  })
  on('env.set', () => ({ value: {} }))
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('command.list', () => ({ value: [] }))
  on('command.register', ($, e) => ({ value: { command: e.name } }))
  on('process.run', () => ({ value: { exitCode: 0, stdout: '{}', stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }))
  on('classic.UserPromptSubmit', () => ({}))
  on('ui.render', { component: 'StatusLine' }, ($, e, next) => {
    drawn = e.props.text
    return next(e)
  })
  return { clock, text: () => drawn }
}

const signalOf = (at: number, motion: string) => ({ [`/signals/${SESSION}.json`]: JSON.stringify({ at, motion }) })

describe('the status line', () => {
  test('plays a correction once in under a second and keeps the new number', OPTIONS, async ($, on) => {
    const { clock, text } = world(on, signalOf(9_990, 'tick'))
    const ui = await $.ui.mount(statusLine(PLAIN))
    expect(text()).toBe(PLAIN)
    await $.classic.UserPromptSubmit({ prompt: 'x', session_id: SESSION })
    await ui.redraw()
    expect(text()).toContain('\x1b[')
    await clock.advance(950)
    await ui.redraw()
    expect(text()).toBe(settledOf(PLAIN, 'tick'))

    await $.classic.UserPromptSubmit({ prompt: 'y', session_id: SESSION })
    await ui.redraw()
    expect(text()).toBe(settledOf(PLAIN, 'tick'))

    const next = '◆ Hunkyard: 12 rules · 10 pending · maint in 8h'
    await ui.redraw({ ...statusLine(next).props })
    expect(text()).toBe(next)
    await ui.unmount()
  })

  test('stays still for another session, an old signal or none', OPTIONS, async ($, on) => {
    const { text } = world(on, signalOf(1_000, 'flash'))
    const ui = await $.ui.mount(statusLine(PLAIN))
    for (const session_id of [SESSION, 'other']) {
      await $.classic.UserPromptSubmit({ prompt: 'x', session_id })
      await ui.redraw()
      expect(text()).toBe(PLAIN)
    }
    await ui.unmount()
  })

  const flashed = async ($: Engine, on: On, options: Record<string, string>, ms: number) => {
    const { clock, text } = world(on, { ...signalOf(9_990, 'flash'), '/tools.json': JSON.stringify({ format: 1, options }) })
    await $.session.start({ surface: 'terminal', isInteractive: true, cwd: '/work' })
    const ui = await $.ui.mount(statusLine(PLAIN))
    await $.classic.UserPromptSubmit({ prompt: 'x', session_id: SESSION })
    const first = text()
    await clock.advance(ms)
    await ui.redraw()
    const later = text()
    await ui.unmount()
    return { first, later }
  }

  test('stays still when the animation is off', OPTIONS, async ($, on) => {
    expect((await flashed($, on, { 'statusline.animation': 'off' }, 100)).later).toBe(PLAIN)
  })

  test('flashes in the colour of the user', OPTIONS, async ($, on) => {
    expect((await flashed($, on, { 'statusline.blocked-color': '#0000ff' }, 100)).later).toContain('\x1b[38;2;21;21;244m◆')
  })

  for (const [speed, ms] of [['fast', 500], ['normal', 900], ['slow', 1800]] as const) {
    test(`plays ${speed} for ${ms} ms`, OPTIONS, async ($, on) => {
      expect((await flashed($, on, { 'statusline.animation-speed': speed }, ms - 150)).later).not.toBe(PLAIN)
    })
    test(`is done after ${ms} ms when ${speed}`, OPTIONS, async ($, on) => {
      expect((await flashed($, on, { 'statusline.animation-speed': speed }, ms + 50)).later).toBe(PLAIN)
    })
  }
})
