import type { EngineInterface, On } from 'claude-code'

import { FRAMES, type Motion, colourOf, frameOf, parseSignal, settledOf } from './animation'
import { isOptionOn, optionText } from './switches'

/** The engine redraws a mod at most ten times a second. */
const FRAME_MS = 100

const FRAMES_AT: Record<string, number> = { fast: 5, normal: FRAMES, slow: 18 }

const COLOUR_OPTIONS = { sweep: 'statusline.rules-color', tick: 'statusline.correction-color', flash: 'statusline.blocked-color' } as const

/** An older signal is from before this session was opened or resumed. */
const FRESH_MS = 5000

let playing: { motion: Motion; frame: number; frames: number; line: string } | null = null
let lastSignalAt = 0

let outdatedLine = ''

function play($: EngineInterface, motion: Motion) {
  const animation = { motion, frame: 0, frames: FRAMES_AT[optionText('statusline.animation-speed')] ?? FRAMES, line: '' }
  playing = animation
  const step = () => {
    if (playing !== animation) return
    animation.frame += 1
    if (animation.frame < animation.frames) {
      $.clock.after(FRAME_MS, step)
    } else {
      playing = null
      outdatedLine = motion === 'tick' ? animation.line : ''
    }
    $.ui.invalidate('ui.render')
  }
  $.ui.invalidate('ui.render')
  $.clock.after(FRAME_MS, step)
}

export async function playSignal($: EngineInterface, signalDir: string, session: string) {
  if (signalDir === '') return
  let text: string
  try {
    text = await $.fs.read(`${signalDir}/${session}.json`)
  } catch {
    return
  }
  const signal = parseSignal(text)
  if (!signal || signal.at <= lastSignalAt) return
  lastSignalAt = signal.at
  if (!isOptionOn('statusline.animation')) return
  if ((await $.clock.now()) - signal.at < FRESH_MS) play($, signal.motion)
}

/** Hunkyard's own status command leaves the events to this mod when the variable is set. */
export async function announceAnimation($: EngineInterface) {
  await $.env.set('HUNKYARD_STATUSLINE_ANIMATED', '1')
}

export function addStatuslineAnimation(on: On, signalDir: string) {
  on('classic.SessionStart', async ($, e, next) => {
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

  on('ui.render', { component: 'StatusLine' }, ($, e, next) => {
    const text = e.props.text ?? ''
    if (!playing) {
      return next(text !== '' && text === outdatedLine ? { ...e, props: { ...e.props, text: settledOf(text, 'tick') } } : e)
    }
    playing.line ||= text
    const { line, motion, frame, frames } = playing
    const light = colourOf(optionText(COLOUR_OPTIONS[motion]))
    return next({ ...e, props: { ...e.props, text: frameOf(line, motion, (frame * (FRAMES - 1)) / (frames - 1), light) } })
  })
}
