import type { EngineInterface } from 'claude-code'

import { type HookReply, runToolsHook } from './tool-hooks'

/** Without tests to run, the hook answers well before this. */
const STATUS_AFTER_MS = 1000

/** The status text stands under the prompt while the test command runs. */
export async function runTestsAfterTurn($: EngineInterface, bin: string, input: Record<string, unknown>): Promise<HookReply> {
  let isShown = false
  const status = $.clock.after(STATUS_AFTER_MS, () => {
    isShown = true
    $.ui.status('running tests…')
  })
  const reply = await runToolsHook($, bin, 'Stop', input)
  status.cancel()
  if (isShown) $.ui.status(undefined)
  return reply
}
