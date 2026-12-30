import type { EngineInterface } from 'claude-code'

const ANSWER_WITHIN_MS = 120_000

export const ALLOW = 'Allow once'
export const KEEP = 'Keep blocked'

/**
 * Asks the user about a blocked call. Resolves to their answer, or to undefined
 * when they dismiss the question, cannot be asked, or take over two minutes.
 *
 * Claude Code leaves an expired question on screen: `onLateAllow` runs when the
 * user allows the call there after all.
 */
export async function askToAllow($: EngineInterface, reason: string, onLateAllow: () => void): Promise<string | undefined> {
  let isExpired = false
  const answered = $.ui.ask(`Hunkyard blocked this: ${reason}. Allow it once?`, { options: [KEEP, ALLOW], header: 'Blocked' }).catch(() => undefined)
  void answered.then(answer => {
    if (isExpired && answer === ALLOW) onLateAllow()
  })
  let stopWaiting = () => {}
  const expired = new Promise<undefined>(resolve => {
    const timer = $.clock.after(ANSWER_WITHIN_MS, () => {
      isExpired = true
      resolve(undefined)
    })
    stopWaiting = () => timer.cancel()
  })
  const answer = await Promise.race([answered, expired])
  stopWaiting()
  return answer
}
