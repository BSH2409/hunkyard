import type { EngineInterface, On } from 'claude-code'

import { isRecord } from '../yard/hooks/json'
import { plural } from '../yard/hooks/text'
import { runHunkyard } from './hunkyard'
import { joined } from './line'

const CHECK_EVERY_MS = 60 * 60_000
const CHECK_TIMEOUT_MS = 5 * 60_000
const INSTALL_TIMEOUT_MS = 10 * 60_000

/** One update to install: a Hunkyard release, or every rule pack with a new version. */
type Offer = { key: 'install-update' | 'install-packs'; text: string; detail: string; argv: string[]; done: string }

let offers: Offer[] = []
let running: Offer | null = null
const failures = new Map<Offer, string>()
let done: string[] = []
let checkedAt: number | null = null

type PackUpdate = { pack: string; added: number; changed: number; removed: number }

const isPackUpdate = (value: unknown): value is PackUpdate =>
  isRecord(value) && typeof value.pack === 'string' && [value.added, value.changed, value.removed].every(Number.isSafeInteger)

export function offersOf(reply: unknown): Offer[] {
  if (!isRecord(reply)) return []
  const found: Offer[] = []
  if (typeof reply.available === 'string' && reply.available !== '') {
    found.push({
      key: 'install-update',
      text: `Hunkyard ${reply.available} is available`,
      detail: '',
      argv: ['update', '--yes'],
      done: `Updated to ${reply.available}`,
    })
  }
  const packs = Array.isArray(reply.packs) ? reply.packs.filter(isPackUpdate) : []
  if (packs.length > 0) {
    const total = (count: 'added' | 'changed' | 'removed') => packs.reduce((sum, pack) => sum + pack[count], 0)
    const counts = (['added', 'changed', 'removed'] as const).flatMap(count => (total(count) > 0 ? [`${total(count)} ${count}`] : []))
    found.push({
      key: 'install-packs',
      text: `${plural(packs.length, 'rule pack')} to update`,
      detail: counts.length > 0 ? `: rules ${counts.join(', ')}` : '',
      argv: ['preferences', 'pack', 'update', '--yes', '--json', ...packs.map(pack => pack.pack)],
      done: `Updated ${plural(packs.length, 'rule pack')}`,
    })
  }
  return found
}

/** hunkyard itself looks up new versions at most once a day; most calls only read what it found. */
export async function checkForUpdates($: EngineInterface) {
  if (running) return
  const now = await $.clock.now()
  if (checkedAt !== null && now - checkedAt < CHECK_EVERY_MS) return
  checkedAt = now
  const { failure, reply } = await runHunkyard($, ['_update-check', '--daily'], CHECK_TIMEOUT_MS)
  if (failure || running) return
  offers = offersOf(reply)
  $.ui.invalidate('ui.render')
}

export async function installUpdate($: EngineInterface, key: string) {
  const offer = offers.find(other => other.key === key)
  if (!offer || running) return
  running = offer
  failures.delete(offer)
  $.ui.invalidate('ui.render')
  const { failure } = await runHunkyard($, offer.argv, INSTALL_TIMEOUT_MS)
  running = null
  if (failure) {
    failures.set(offer, failure)
  } else {
    offers = offers.filter(other => other !== offer)
    done = [...done, offer.done]
  }
  $.ui.invalidate('ui.render')
}

export function forgetInstalled() {
  done = []
}

/** What the dashboard shows of the updates: a row for each one to install, then what was installed. */
export function updatesShown() {
  return {
    done,
    rows: offers.map(offer => {
      const why = failures.get(offer)
      return {
        key: offer.key,
        text: why ? `Update failed: ${why}` : offer.text + offer.detail,
        hasFailed: Boolean(why),
        isRunning: running === offer,
      }
    }),
  }
}

export function addUpdateNotice(on: On) {
  on('ui.render', { component: 'StatusLine' }, ($, e, next) => {
    if (offers.length === 0) return next(e)
    const notice = [...offers.map(({ text }) => text), '/hunkyard tools'].join(' · ')
    const lines = (e.props.text ?? '').trimEnd().split('\n')
    const last = lines.pop() ?? ''
    const text = [...lines, joined(last, `${last && ' · '}\x1b[2m${notice}\x1b[22m`, e.props.columns)].join('\n')
    return next({ ...e, props: { ...e.props, text } })
  })
}
