import type { EngineInterface, On, SessionUsage } from 'claude-code'

import { isRecord } from '../yard/hooks/json'
import { isOn, isOptionOn } from './switches'

type Measured = Pick<SessionUsage, 'context' | 'rateLimits' | 'cost'>

const AMBER_FROM = 75
const RED_FROM = 90
const GAP = '  '

const CONTROL_SEQUENCES = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g
const TWO_COLUMNS =
  /\p{Emoji_Presentation}|\ufe0f|[\u1100-\u115f\u2e80-\ua4cf\uac00-\ud7a3\uf900-\ufaff\ufe30-\ufe6f\uff00-\uff60\uffe0-\uffe6\u{20000}-\u{3fffd}]/u
const graphemes = new Intl.Segmenter()

let measured: Measured | null = null
/** The padding of the statusLine setting, which the site's columns include, on each side. */
let padding = 0

export async function readUsage($: EngineInterface) {
  try {
    const setting = await $.settings.read({ key: 'statusLine' })
    padding = isRecord(setting) && typeof setting.padding === 'number' ? setting.padding : 0
    measured = await $.session.usage()
  } catch {
    // The tools that start after it matter more than the first figures; session.measure brings the next.
    return
  }
  $.ui.invalidate('ui.render')
}

function columnsOf(text: string): number {
  let columns = 0
  for (const { segment } of graphemes.segment(text.replace(CONTROL_SEQUENCES, ''))) columns += TWO_COLUMNS.test(segment) ? 2 : 1
  return columns
}

function percentage(label: string, percent: number | undefined): string[] {
  if (percent === undefined) return []
  const shown = Math.round(percent)
  const text = `${label} ${shown}%`
  if (shown >= RED_FROM) return [`\x1b[31m${text}\x1b[39m`]
  return [shown >= AMBER_FROM ? `\x1b[33m${text}\x1b[39m` : text]
}

/** The figures Claude Code sent that the user wants, the first to go on a narrow terminal last. */
function figuresOf({ context, rateLimits, cost }: Measured): string[] {
  const limit = (kind: string) => rateLimits.find(other => other.kind === kind)?.percentUsed
  return [
    ...(isOptionOn('usage.context') ? percentage('context', context.percent) : []),
    ...(isOptionOn('usage.five-hours') ? percentage('5h', limit('five_hour')) : []),
    ...(isOptionOn('usage.week') ? percentage('week', limit('seven_day')) : []),
    // The cost is zero, not missing, before the first reply.
    ...(isOptionOn('usage.cost') && cost && cost.usd > 0 ? [`$${cost.usd.toFixed(2)}`] : []),
  ]
}

function withFigures(text: string, figures: string[], columns: number, maxRows: number): string {
  const lines = text.trimEnd().split('\n')
  // Claude Code cuts a text to maxRows only when a mod changed it.
  if (lines.length > maxRows) return text
  // The last line, where the update notice and the Yard's schedule go too.
  const last = lines.pop() ?? ''
  // The reset keeps a colour the status command left open off the figures.
  const start = last === '' ? '' : `${last}\x1b[0m${GAP}`
  for (let count = figures.length; count > 0; count -= 1) {
    const line = start + figures.slice(0, count).join(GAP)
    if (columnsOf(line) <= columns) return [...lines, line].join('\n')
  }
  return text
}

/** Added after every other StatusLine hook, so that it measures the line with all they add. */
export function addUsage(on: On) {
  on('session.measure', ($, e, next) => {
    measured = e
    $.ui.invalidate('ui.render')
    return next(e)
  })
  on('classic.SessionStart', { source: ['resume', 'clear', 'compact', 'fork'] }, async ($, e, next) => {
    const result = await next(e)
    await readUsage($)
    return result
  })

  on('ui.render', { component: 'StatusLine' }, ($, e, next) => {
    if (!isOn('usage') || !measured) return next(e)
    const { text, columns, maxRows } = e.props
    return next({ ...e, props: { ...e.props, text: withFigures(text ?? '', figuresOf(measured), columns - 2 * padding, maxRows) } })
  })
}
