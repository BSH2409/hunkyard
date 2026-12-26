import type { EngineInterface, Register } from 'claude-code'

import { FRAMES, type Motion, frameOf, parseSignal, settledOf } from './animation'

/** The engine redraws a mod at most ten times a second. */
const FRAME_MS = 100

/** An older signal is from before this session was opened or resumed. */
const FRESH_MS = 5000

/** line is the status line as it read when the animation began. */
let playing: { motion: Motion; frame: number; line: string } | null = null
let lastSignal = 0

// The line a finished tick has outdated, until the status command prints a new one.
let outdated = ''

function play($: EngineInterface, motion: Motion) {
  const animation = { motion, frame: 0, line: '' }
  playing = animation
  const step = () => {
    if (playing !== animation) return
    animation.frame += 1
    if (animation.frame < FRAMES) {
      $.clock.after(FRAME_MS, step)
    } else {
      playing = null
      outdated = motion === 'tick' ? animation.line : ''
    }
    $.ui.invalidate('ui.render')
  }
  $.ui.invalidate('ui.render')
  $.clock.after(FRAME_MS, step)
}

/** Plays what Hunkyard's own hook, which has just run, says it did. */
async function playSignal($: EngineInterface, signalDir: string, session: string) {
  let text: string
  try {
    text = await $.fs.read(`${signalDir}/${session}.json`)
  } catch {
    return
  }
  const signal = parseSignal(text)
  if (!signal || signal.at <= lastSignal) return
  lastSignal = signal.at
  if ((await $.clock.now()) - signal.at < FRESH_MS) play($, signal.motion)
}

export const register: Register = (on, options) => {
  const signalDir = String(options.signalDir ?? '')
  if (signalDir === '') return

  on('session.start', async ($, e, next) => {
    // Hunkyard's own status command then leaves the events to this mod.
    await $.env.set('HUNKYARD_STATUSLINE_ANIMATED', '1')
    return next(e)
  })

  on('classic.SessionStart', async ($, e, next) => {
    const result = await next(e)
    await playSignal($, signalDir, e.session_id)
    return result
  })
  on('classic.UserPromptSubmit', async ($, e, next) => {
    const result = await next(e)
    await playSignal($, signalDir, e.session_id)
    return result
  })
  on('classic.PreToolUse', async ($, e, next) => {
    const result = await next(e)
    await playSignal($, signalDir, e.session_id)
    return result
  })
  on('classic.PostToolUse', async ($, e, next) => {
    const result = await next(e)
    await playSignal($, signalDir, e.session_id)
    return result
  })
  on('classic.Stop', async ($, e, next) => {
    const result = await next(e)
    await playSignal($, signalDir, e.session_id)
    return result
  })

  on('ui.render', { component: 'StatusLine' }, ($, e, next) => {
    const text = e.props.text ?? ''
    if (!playing) {
      return next(text !== '' && text === outdated ? { ...e, props: { ...e.props, text: settledOf(text, 'tick') } } : e)
    }
    playing.line ||= text
    return next({ ...e, props: { ...e.props, text: frameOf(playing.line, playing.motion, playing.frame) } })
  })
}
