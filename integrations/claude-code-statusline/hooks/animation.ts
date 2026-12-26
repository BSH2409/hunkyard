// The frames of Hunkyard's part of the status line, as text with SGR colours.

export type Motion = 'sweep' | 'tick' | 'flash'

/** What Hunkyard's hooks write for this session: internal/preferences/announcements.go. */
export type Signal = { at: number; motion: Motion }

export const FRAMES = 9

type Colour = readonly [number, number, number]

const GREY: Colour = [120, 120, 120]
const CYAN: Colour = [90, 235, 255]
const AMBER: Colour = [255, 200, 60]
const RED: Colour = [255, 90, 90]

const SWEEP_WIDTH = 14
const HUNKYARD_PART = /◆ Hunkyard: [^\x1b\n]*/
const PENDING = /\d+(?= pending)/

const mix = (to: Colour, share: number) => GREY.map((from, i) => Math.round(from + (to[i]! - from) * share)).join(';')

/** Text lit up by share, 0 to 1. The engine draws the line dim, so lit text turns that off and on again. */
const lit = (text: string, colour: Colour, share: number) => (share <= 0 || text === '' ? text : `\x1b[22;38;2;${mix(colour, share)}m${text}\x1b[39;2m`)

/** A band of light crosses the text from left to right. */
function sweep(text: string, frame: number): string {
  const letters = [...text]
  const centre = (frame / (FRAMES - 1)) * (letters.length + 2 * SWEEP_WIDTH) - SWEEP_WIDTH
  return letters.map((letter, i) => lit(letter, CYAN, 1 - Math.abs(i - centre) / SWEEP_WIDTH)).join('')
}

/** The pending number rolls up by one, glows and settles. */
function tick(text: string, frame: number): string {
  const rolling = frame === 2 || frame === 3
  return text.replace(PENDING, before => {
    const number = rolling ? '▴'.padStart(before.length) : frame < 2 ? before : String(Number(before) + 1)
    return lit(number, AMBER, frame < 5 ? 1 : 1 - (frame - 4) / 5)
  })
}

const flash = (text: string, frame: number) => lit(text, RED, 1 - frame / (FRAMES - 1))

const MOTIONS: Record<Motion, (text: string, frame: number) => string> = { sweep, tick, flash }

/** The status line with Hunkyard's part at one frame of motion; the rest of the line, and a line without that part, stay as they are. */
export const frameOf = (line: string, motion: Motion, frame: number): string => line.replace(HUNKYARD_PART, part => MOTIONS[motion](part, frame))

/** The line as it reads once motion is over: Claude Code runs the status command again only with the next message. */
export const settledOf = (line: string, motion: Motion): string =>
  motion === 'tick' ? line.replace(HUNKYARD_PART, part => part.replace(PENDING, before => String(Number(before) + 1))) : line

export function parseSignal(text: string): Signal | null {
  try {
    const { at, motion } = JSON.parse(text) as Partial<Signal>
    return typeof at === 'number' && motion !== undefined && Object.hasOwn(MOTIONS, motion) ? { at, motion } : null
  } catch {
    return null
  }
}
