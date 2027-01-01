import type { EngineInterface } from 'claude-code'

/** The optional tools, their options and the format of internal/tools. */
export type ToolId = 'copy' | 'usage' | 'undo' | 'command-guard' | 'secret-guard' | 'handoff' | 'tests' | 'notify'

/** The options that the plugin reads, with their defaults. */
const DEFAULTS = {
  'usage.context': 'on',
  'usage.five-hours': 'on',
  'usage.week': 'on',
  'usage.cost': 'on',
  'tests.minutes': '2',
  'notify.quiet-minutes': '3',
}

const FORMAT = 1

let switchesFile = ''
let switchedOn = new Set<string>()
let isWebhookSet = false
/** What differs from the default. */
let options: Record<string, unknown> = {}

export const setSwitchesFile = (path: string) => {
  switchesFile = path
}

export const isOn = (id: ToolId) => switchedOn.has(id)

export const hasWebhook = () => isWebhookSet

const optionText = (key: keyof typeof DEFAULTS) => {
  const text = options[key]
  return typeof text === 'string' ? text : DEFAULTS[key]
}

export const isOptionOn = (key: keyof typeof DEFAULTS) => optionText(key) === 'on'

export const optionNumber = (key: keyof typeof DEFAULTS) => Number(optionText(key)) || Number(DEFAULTS[key])

function parseSwitches(text: string): { ids: string[]; webhook?: unknown; options?: Record<string, unknown> } {
  try {
    const { format, claude, webhook, options } = JSON.parse(text) as { format?: unknown; claude?: Record<string, unknown>; webhook?: unknown; options?: Record<string, unknown> }
    if (format !== FORMAT) return { ids: [] }
    return { ids: Object.entries(claude ?? {}).flatMap(([id, state]) => (state === true ? [id] : [])), webhook, options }
  } catch {
    return { ids: [] }
  }
}

/** Every optional tool is off when the file is missing, damaged or from a newer Hunkyard. */
export async function readSwitches($: EngineInterface) {
  const { ids, webhook, options: set } = parseSwitches(await $.fs.read(switchesFile).catch(() => ''))
  switchedOn = new Set(ids)
  options = set ?? {}
  isWebhookSet = typeof webhook === 'string' && webhook !== ''
}
