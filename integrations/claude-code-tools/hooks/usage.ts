import type { EngineInterface, On, SessionUsage } from 'claude-code'

import { isRecord } from '../yard/hooks/json'
import { columnsOf, joined } from './line'
import { isOn, isOptionOn, optionList, optionNumber } from './switches'

type Measured = Pick<SessionUsage, 'context' | 'rateLimits' | 'cost'>

const GAP = '  '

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

function percentage(label: string, percent: number | undefined): string[] {
  if (percent === undefined) return []
  const shown = Math.round(percent)
  const text = `${label} ${shown}%`
  if (shown >= optionNumber('statusline.red')) return [`\x1b[31m${text}\x1b[39m`]
  return [shown >= optionNumber('statusline.amber') ? `\x1b[33m${text}\x1b[39m` : text]
}

const isWanted = (figure: 'context' | 'five-hours' | 'week' | 'cost') => isOptionOn(`usage.${figure}`) && !optionList('statusline.items').includes(figure)

/** The figures Claude Code sent that the user wants and the status line does not show already, the first to go on a narrow terminal last. */
function figuresOf({ context, rateLimits, cost }: Measured): string[] {
  const limit = (kind: string) => rateLimits.find(other => other.kind === kind)?.percentUsed
  return [
    ...(isWanted('context') ? percentage('context', context.percent) : []),
    ...(isWanted('five-hours') ? percentage('5h', limit('five_hour')) : []),
    ...(isWanted('week') ? percentage('week', limit('seven_day')) : []),
    // The cost is zero, not missing, before the first reply.
    ...(isWanted('cost') && cost && cost.usd > 0 ? [`$${cost.usd.toFixed(2)}`] : []),
  ]
}

function withFigures(text: string, figures: string[], columns: number, maxRows: number): string {
  const lines = text.trimEnd().split('\n')
  // Claude Code cuts a text to maxRows only when a mod changed it.
  if (lines.length > maxRows) return text
  // The last line, where the update notice and the Yard's schedule go too.
  const last = lines.pop() ?? ''
  // The reset keeps a colour the status command left open off the figures.
  const gap = last === '' ? '' : `\x1b[0m${GAP}`
  for (let count = figures.length; count > 0; count -= 1) {
    const line = joined(last, gap + figures.slice(0, count).join(GAP), columns)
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
