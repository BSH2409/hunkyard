export type Motion = 'sweep' | 'tick' | 'flash'

/** What Hunkyard's hooks write for this session: internal/preferences/announcements.go. */
export type Signal = { at: number; motion: Motion }

export const FRAMES = 9

type Colour = readonly [number, number, number]

/** What a letter goes back to: code selects it, and is empty for the terminal's own colour. */
type Ink = { code: string; colour: Colour }

const GREY: Colour = [168, 168, 168]

/** In the order of their codes from 31. A terminal does not tell which shades it draws them in. */
const NAMED: Record<string, Colour> = {
  red: [255, 90, 90],
  green: [90, 220, 120],
  yellow: [255, 200, 60],
  blue: [90, 150, 255],
  magenta: [230, 110, 230],
  cyan: [90, 235, 255],
  white: [235, 235, 235],
}

/** A colour as the options have it: #rrggbb, or the name of one. */
export function colourOf(text: string): Colour {
  const channels = /^#(..)(..)(..)$/.exec(text)
  return channels ? [parseInt(channels[1]!, 16), parseInt(channels[2]!, 16), parseInt(channels[3]!, 16)] : (NAMED[text] ?? GREY)
}

function shadeOf(codes: number[]): Colour {
  const [code = 0, kind, r = 0, g = 0, b = 0] = codes
  if (code !== 38) return Object.values(NAMED)[(code % 10) - 1] ?? GREY
  if (kind === 2) return [r, g, b]
  if (r < 16 || r > 231) return GREY
  const level = (step: number) => (step === 0 ? 0 : 55 + 40 * step)
  return [level(Math.floor((r - 16) / 36)), level(Math.floor((r - 16) / 6) % 6), level((r - 16) % 6)]
}

/** The ink that text leaves the terminal with. */
function inkAfter(text: string): Ink {
  let ink: Ink = { code: '', colour: GREY }
  for (const [, sequence = ''] of text.matchAll(/\x1b\[([\d;]*)m/g)) {
    const codes = sequence.split(';').map(Number)
    while (codes.length > 0) {
      const code = codes[0]!
      const colour = codes.splice(0, code !== 38 && code !== 48 ? 1 : codes[1] === 2 ? 5 : 3)
      if (code === 0 || code === 39) ink = { code: '', colour: GREY }
      else if ((code >= 30 && code <= 38) || (code >= 90 && code <= 97)) ink = { code: colour.join(';'), colour: shadeOf(colour) }
    }
  }
  return ink
}

const SWEEP_WIDTH = 14
const HUNKYARD_PART = /◆ Hunkyard: [^\x1b\n]*/
const PENDING = /\d+(?= pending)/

const mix = (from: Colour, to: Colour, share: number) => from.map((channel, i) => Math.round(channel + (to[i]! - channel) * share)).join(';')

const lit = (text: string, light: Colour, share: number, ink: Ink) => (share <= 0 || text === '' ? text : `\x1b[38;2;${mix(ink.colour, light, share)}m${text}\x1b[${ink.code || 39}m`)

function sweep(text: string, frame: number, light: Colour, ink: Ink): string {
  const letters = [...text]
  const centre = (frame / (FRAMES - 1)) * (letters.length + 2 * SWEEP_WIDTH) - SWEEP_WIDTH
  return letters.map((letter, i) => lit(letter, light, 1 - Math.abs(i - centre) / SWEEP_WIDTH, ink)).join('')
}

function tick(text: string, frame: number, light: Colour, ink: Ink): string {
  const rolling = frame >= 2 && frame < 4
  return text.replace(PENDING, before => {
    const number = rolling ? '▴'.padStart(before.length) : frame < 2 ? before : String(Number(before) + 1)
    return lit(number, light, frame < 5 ? 1 : 1 - (frame - 4) / 5, ink)
  })
}

const flash = (text: string, frame: number, light: Colour, ink: Ink) => lit(text, light, 1 - frame / (FRAMES - 1), ink)

const MOTIONS: Record<Motion, typeof sweep> = { sweep, tick, flash }

/** frame goes from 0 to FRAMES - 1, and can lie between two. */
export const frameOf = (line: string, motion: Motion, frame: number, light: Colour): string =>
  line.replace(HUNKYARD_PART, (part, start: number) => MOTIONS[motion](part, frame, light, inkAfter(line.slice(0, start))))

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
