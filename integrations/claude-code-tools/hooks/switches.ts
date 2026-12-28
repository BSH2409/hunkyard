import type { EngineInterface } from 'claude-code'

/** The optional tools and the format of internal/tools/switches.go. */
export type ToolId = 'copy' | 'usage' | 'undo' | 'command-guard' | 'secret-guard' | 'handoff' | 'tests'

const FORMAT = 1

let on = new Set<string>()

export const isOn = (id: ToolId) => on.has(id)

function parseSwitches(text: string): Set<string> {
  try {
    const { format, claude } = JSON.parse(text) as { format?: unknown; claude?: Record<string, unknown> }
    return new Set(format === FORMAT ? Object.entries(claude ?? {}).flatMap(([id, state]) => (state === true ? [id] : [])) : [])
  } catch {
    return new Set()
  }
}

/** Every optional tool is off when the file is missing, damaged or from a newer Hunkyard. */
export async function readSwitches($: EngineInterface, path: string) {
  on = parseSwitches(await $.fs.read(path).catch(() => ''))
}
