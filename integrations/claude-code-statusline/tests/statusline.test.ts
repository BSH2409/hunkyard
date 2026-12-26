import type { On } from 'claude-code'
import { describe, expect, mock, test } from 'claude-code/testing'

import { FRAMES, frameOf, parseSignal, settledOf } from '../hooks/animation'

const PLAIN = '◆ Hunkyard: 12 rules · 9 pending · maint in 8h'
const LINE = `\x1b[96mmodel\x1b[0m │ ${PLAIN}`
const SESSION = 'abc-123'
const OPTIONS = { options: { signalDir: '/signals' } }

const plain = (text: string | null) => (text ?? '').replace(/\x1b\[[0-9;]*m/g, '')

describe('the frames', () => {
  test('leave the text as it is, except for the number that ticks', () => {
    for (let frame = 0; frame < FRAMES; frame += 1) {
      expect(plain(frameOf(LINE, 'sweep', frame))).toBe(plain(LINE))
      expect(plain(frameOf(LINE, 'flash', frame))).toBe(plain(LINE))
      expect(frameOf(LINE, 'sweep', frame).startsWith('\x1b[96mmodel\x1b[0m │ ')).toBe(true)
    }
    expect(plain(frameOf(PLAIN, 'tick', 0))).toContain('9 pending')
    expect(plain(frameOf(PLAIN, 'tick', 2))).toContain('▴ pending')
    expect(plain(frameOf(PLAIN, 'tick', 5))).toContain('10 pending')
    expect(settledOf(PLAIN, 'tick')).toBe(PLAIN.replace('9 pending', '10 pending'))
  })

  test('leave a line without Hunkyard alone', () => {
    expect(frameOf('main · 42%', 'flash', 0)).toBe('main · 42%')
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
    plugin: 'hunkyard-statusline',
    surface: 'terminal',
    component: 'StatusLine',
    viewport: { columns: 160, rows: 40 },
    props: { text, isManaged: false, isWorking: false, maxRows: 5, columns: 160 },
  }) as const

/** Hunkyard's hook and the engine beneath the mod: signals holds what each session's file says. */
function world(on: On, signals: Record<string, string>) {
  const clock = mock.clock(on, { now: 10_000 })
  let drawn: string | null = null
  on('fs.read', ($, e) => {
    const text = signals[e.path]
    if (text === undefined) throw new Error('ENOENT')
    return { value: text }
  })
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
})
