import type { EngineInterface } from 'claude-code'

/** The optional tools and the format of internal/tools/switches.go. */
export type ToolId = 'copy' | 'usage' | 'undo' | 'command-guard' | 'secret-guard' | 'handoff' | 'tests' | 'notify'

const FORMAT = 1

let on = new Set<string>()
let isWebhookSet = false

export const isOn = (id: ToolId) => on.has(id)

export const hasWebhook = () => isWebhookSet

function parseSwitches(text: string): { ids: string[]; webhook?: unknown } {
  try {
    const { format, claude, webhook } = JSON.parse(text) as { format?: unknown; claude?: Record<string, unknown>; webhook?: unknown }
    if (format !== FORMAT) return { ids: [] }
    return { ids: Object.entries(claude ?? {}).flatMap(([id, state]) => (state === true ? [id] : [])), webhook }
  } catch {
    return { ids: [] }
  }
}

/** Every optional tool is off when the file is missing, damaged or from a newer Hunkyard. */
export async function readSwitches($: EngineInterface, path: string) {
  const { ids, webhook } = parseSwitches(await $.fs.read(path).catch(() => ''))
  on = new Set(ids)
  isWebhookSet = typeof webhook === 'string' && webhook !== ''
}
