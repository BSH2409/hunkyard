import type { Click, Line, Region } from '../types'

const graphemes = new Intl.Segmenter()
const WIDE = /\p{Emoji_Presentation}|\uFE0F|\u20E3|[\p{sc=Han}\p{sc=Hiragana}\p{sc=Katakana}\p{sc=Hangul}\u3000-\u303E\uFF01-\uFF60]/u

const clustersOf = (text: string) => Array.from(graphemes.segment(text), ({ segment }) => segment)
const cellsOf = (cluster: string) => (WIDE.test(cluster) ? 2 : 1)

// Width is counted in terminal cells.
export const widthOf = (text: string) => clustersOf(text).reduce((width, cluster) => width + cellsOf(cluster), 0)

function cut(text: string, width: number): string {
  let head = ''
  for (const cluster of clustersOf(text)) {
    width -= cellsOf(cluster)
    if (width < 0) break
    head += cluster
  }
  return head
}

export function fit(text: string, width: number): string {
  if (widthOf(text) <= width) return text
  if (width <= 1) return cut(text, width)
  return cut(text, width - 1) + '…'
}

export const padRight = (text: string, width: number) => text + ' '.repeat(Math.max(0, width - widthOf(text)))

export const flat = (text: string) => text.replace(/\s+/g, ' ').trim()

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
    const parts = hardWrap(word, room)
    current = parts.pop()!
    lines.push(...parts)
  }
  if (current !== '') lines.push(current)
  return lines
}

export function hardWrap(text: string, width: number): string[] {
  const lines: string[] = []
  while (widthOf(text) > Math.max(1, width)) {
    const head = cut(text, width) || clustersOf(text)[0]!
    lines.push(head)
    text = text.slice(head.length)
  }
  return text === '' && lines.length > 0 ? lines : [...lines, text]
}

export const plural = (count: number, noun: string) => `${count} ${noun}${count === 1 ? '' : 's'}`

export const windowStart = (cursor: number, count: number, rows: number) => Math.max(0, Math.min(cursor - Math.floor(rows / 2), count - rows))

export type Drawn = Line & { clicks?: Omit<Region, 'row'>[] }

export const plain = (texts: string[], tone?: Line['tone']): Drawn[] => texts.map(text => (tone ? { text, tone } : { text }))

export function hanging(head: string, text: string, width: number, tone?: Line['tone']): Drawn[] {
  const indent = ' '.repeat(widthOf(head))
  return plain(
    wrap(text, width - widthOf(head)).map((part, at) => (at === 0 ? head : indent) + part),
    tone,
  )
}

const LABEL_WIDTH = 10

export const labelled = (label: string, value: string, width: number) => hanging(padRight(label, LABEL_WIDTH), value, width)

export const clickable = (line: Drawn, click: Click): Drawn => ({ ...line, clicks: [{ from: 0, to: widthOf(line.text), click }] })

export const prefixed = (prefix: string, line: Drawn): Drawn => ({
  ...line,
  text: prefix + line.text,
  ...(line.clicks ? { clicks: line.clicks.map(span => ({ ...span, from: span.from + widthOf(prefix), to: span.to + widthOf(prefix) })) } : {}),
})

export function framed(lines: Drawn[], columns: number): { lines: Line[]; regions: Region[] } {
  const regions: Region[] = []
  const drawn = lines.map((line, row) => {
    const text = fit(line.text, columns)
    for (const span of line.clicks ?? []) {
      const to = Math.min(span.to, widthOf(text))
      if (span.from < to) regions.push({ row, from: span.from, to, click: span.click })
    }
    return line.tone ? { text, tone: line.tone } : { text }
  })
  return { lines: drawn, regions }
}

export type Hint = { key: string; label: string }

const HINT_GAP = '  '

// The model's esc: Escape never reaches the pane, which maps ctrl+g to it.
export const CANCEL_KEY = 'ctrl+g'

export const keyDisplay = (key: string) => (key === ' ' ? 'space' : key === 'esc' ? CANCEL_KEY : key)

const hintText = (hint: Hint) => `${keyDisplay(hint.key)} ${hint.label}`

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

export const packHints = (hints: Hint[], width: number) => packed(hints.map(hintText), HINT_GAP, width)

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
