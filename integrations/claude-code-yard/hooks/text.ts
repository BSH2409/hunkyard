// Text measured, cut and wrapped for the pane, and lines that carry where
// they can be clicked. Width is counted in characters (code points), as the
// hunkyard-tui mod's model does.

import type { Click, Line, Region, Span } from '../types'

export const widthOf = (text: string) => [...text].length

/**
 * The terminal cells text takes: two for an emoji, and for a character a
 * variation selector or keycap mark turns into one; none for a mark or for
 * the parts of a joined emoji after its first. widthOf counts characters,
 * which is what the rest of the pane lays out by; a table that lines up
 * names with emoji needs cells.
 */
export function cellWidth(text: string): number {
  let width = 0
  let last = 0
  let joined = false
  for (const char of text) {
    const code = char.codePointAt(0)!
    if (code === 0x200d) {
      joined = true
      continue
    }
    if (code === 0xfe0f || code === 0x20e3) {
      if (last === 1) [width, last] = [width + 1, 2]
      continue
    }
    if (/\p{M}/u.test(char)) continue
    if (joined) {
      joined = false
      continue
    }
    last = /\p{Extended_Pictographic}/u.test(char) ? 2 : 1
    width += last
  }
  return width
}

/** Fits text in width characters, ending a shortened text with "…". */
export function fit(text: string, width: number): string {
  const chars = [...text]
  if (chars.length <= width) return text
  if (width <= 1) return chars.slice(0, Math.max(0, width)).join('')
  return chars.slice(0, width - 1).join('') + '…'
}

export const padRight = (text: string, width: number) => text + ' '.repeat(Math.max(0, width - widthOf(text)))

/** One line: runs of whitespace, line breaks included, become one space. */
export const flat = (text: string) => text.replace(/\s+/g, ' ').trim()

/** Breaks text into lines of at most width characters at spaces, and inside words longer than a line. */
export function wrap(text: string, width: number): string[] {
  const room = Math.max(1, width)
  const lines: string[] = []
  let current = ''
  for (const word of text.split(/\s+/).filter(Boolean)) {
    if (current !== '' && widthOf(current) + 1 + widthOf(word) <= room) {
      current += ' ' + word
      continue
    }
    if (current !== '') lines.push(current)
    let rest = [...word]
    while (rest.length > room) {
      lines.push(rest.slice(0, room).join(''))
      rest = rest.slice(room)
    }
    current = rest.join('')
  }
  if (current !== '') lines.push(current)
  return lines
}

/** Breaks text at exactly width characters, keeping every space: the editor's lines. */
export function hardWrap(text: string, width: number): string[] {
  const chars = [...text]
  const room = Math.max(1, width)
  const lines: string[] = []
  for (let at = 0; at < chars.length; at += room) lines.push(chars.slice(at, at + room).join(''))
  return lines.length > 0 ? lines : ['']
}

export const plural = (count: number, noun: string) => `${count} ${noun}${count === 1 ? '' : 's'}`

/** The first row shown of count rows when rows fit: the cursor sits in the middle unless an end is in view. */
export const windowStart = (cursor: number, count: number, rows: number) => Math.max(0, Math.min(cursor - Math.floor(rows / 2), count - rows))

// ── Lines ───────────────────────────────────────────────────────────────

/** A line as laid out, with the cells where a click means something. */
export type Drawn = Line & { clicks?: Omit<Region, 'row'>[] }

export const plain = (texts: string[], tone?: Line['tone']): Drawn[] => texts.map(text => (tone ? { text, tone } : { text }))

/** Text wrapped beside head, the following lines indented under it. */
export function hanging(head: string, text: string, width: number, tone?: Line['tone']): Drawn[] {
  const indent = ' '.repeat(widthOf(head))
  return plain(
    wrap(text, width - widthOf(head)).map((part, at) => (at === 0 ? head : indent) + part),
    tone,
  )
}

const LABEL_WIDTH = 10

/** value wrapped beside its label, the labels in one column. */
export const labelled = (label: string, value: string, width: number) => hanging(padRight(label, LABEL_WIDTH), value, width)

/** The whole of line means click. */
export const clickable = (line: Drawn, click: Click): Drawn => ({ ...line, clicks: [{ from: 0, to: widthOf(line.text), click }] })

/** Line with prefix before it, its clicks moved along. */
export const prefixed = (prefix: string, line: Drawn): Drawn => ({
  ...line,
  text: prefix + line.text,
  ...(line.spans ? { spans: [{ text: prefix }, ...line.spans] } : {}),
  ...(line.clicks ? { clicks: line.clicks.map(span => ({ ...span, from: span.from + widthOf(prefix), to: span.to + widthOf(prefix) })) } : {}),
})

/** spans cut down to text, which fit made from their joined text: the span text ends in takes its "…". */
export function cutSpans(spans: Span[], text: string): Span[] {
  const cut: Span[] = []
  let rest = text
  for (const span of spans) {
    if (rest === '') break
    if (rest.startsWith(span.text)) {
      cut.push(span)
      rest = rest.slice(span.text.length)
      continue
    }
    cut.push({ ...span, text: rest })
    break
  }
  return cut
}

/** The lines cut to columns, and their clicks as regions inside what is left. */
export function framed(lines: Drawn[], columns: number): { lines: Line[]; regions: Region[] } {
  const regions: Region[] = []
  const drawn = lines.map((line, row) => {
    const text = fit(line.text, columns)
    for (const span of line.clicks ?? []) {
      const to = Math.min(span.to, widthOf(text))
      if (span.from < to) regions.push({ row, from: span.from, to, click: span.click })
    }
    const { clicks: _, ...rest } = line
    return { ...rest, text, ...(line.spans ? { spans: cutSpans(line.spans, text) } : {}) }
  })
  return { lines: drawn, regions }
}

// ── Hints ───────────────────────────────────────────────────────────────

export type Hint = { key: string; label: string }

const HINT_GAP = '  '

// The model's esc: Escape never reaches the pane, which maps ctrl+g to it.
export const CANCEL_KEY = 'ctrl+g'

/** A space is shown as the word, and esc as the key the pane takes for it. */
export const keyDisplay = (key: string) => (key === ' ' ? 'space' : key === 'esc' ? CANCEL_KEY : key)

const hintText = (hint: Hint) => `${keyDisplay(hint.key)} ${hint.label}`

/** Joins parts with sep into lines of at most width characters, breaking only between parts. */
export function packed(parts: string[], sep: string, width: number): string[] {
  const lines: string[] = []
  let current = ''
  for (const part of parts) {
    if (current !== '' && widthOf(current) + widthOf(sep) + widthOf(part) > width) {
      lines.push(current + sep.trimEnd())
      current = ''
    }
    current += (current === '' ? '' : sep) + part
  }
  if (current !== '') lines.push(current)
  return lines
}

/** Joins hints into lines of at most width characters without splitting a key from its label. */
export const packHints = (hints: Hint[], width: number) => packed(hints.map(hintText), HINT_GAP, width)

/**
 * Joins leading then trailing hints in width characters. Short of room it
 * drops leading hints from the end, then trailing ones except the last
 * pinned, and marks each run of dropped hints with "…".
 */
export function fitHints(leading: Hint[], trailing: Hint[], width: number, pinned: number): string {
  const hints = [...leading, ...trailing]
  const dropOrder: number[] = []
  for (let at = leading.length - 1; at >= 0; at--) dropOrder.push(at)
  for (let at = hints.length - pinned - 1; at >= leading.length; at--) dropOrder.push(at)
  const dropped = hints.map(() => false)
  const joined = () => {
    const parts: string[] = []
    hints.forEach((hint, at) => {
      if (!dropped[at]) parts.push(hintText(hint))
      else if (parts.at(-1) !== '…') parts.push('…')
    })
    return parts.join(HINT_GAP)
  }
  let text = joined()
  for (const at of dropOrder) {
    if (widthOf(text) <= width) break
    dropped[at] = true
    text = joined()
  }
  return text
}
