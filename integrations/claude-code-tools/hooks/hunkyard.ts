import type { EngineInterface, ProcessRunResult } from 'claude-code'

import { isRecord } from '../yard/hooks/json'

const FIRST_LINE_MAX = 200

let hunkyardBin = 'hunkyard'

export const setHunkyardBin = (path: string) => {
  hunkyardBin = path
}

export const firstLine = (text: string) => (text.trim().split('\n')[0] ?? '').trim().slice(0, FIRST_LINE_MAX)

/** Resolves what went wrong as `failure`, which is empty after a run that worked. */
export async function runHunkyard($: EngineInterface, argv: string[], timeoutMs: number, stdin?: string): Promise<{ failure: string; reply: unknown }> {
  let run: ProcessRunResult
  try {
    run = await $.process.run([hunkyardBin, ...argv], { timeoutMs, stdin })
  } catch (error) {
    return { failure: firstLine(String(error)) || `${hunkyardBin} did not finish`, reply: null }
  }
  let reply: unknown = null
  try {
    reply = JSON.parse(run.stdout)
  } catch {
    // Some commands print text.
  }
  if (run.exitCode === 0) return { failure: '', reply }
  const refusal = isRecord(reply) && typeof reply.error === 'string' ? reply.error : ''
  return { failure: refusal || firstLine(run.stderr) || firstLine(run.stdout) || `exit code ${run.exitCode}`, reply }
}
