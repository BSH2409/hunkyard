import type { Register } from 'claude-code'

import { addYardHooks, startYard } from '../yard/hooks/register'
import { addCopyButton } from './copy-button'
import { addDashboard, registerToolsCommand } from './dashboard'
import { addStatuslineAnimation, announceAnimation, playSignal } from './status-line'
import { readSwitches } from './switches'
import { addUpdateNotice, checkForUpdates } from './updates'

export const register: Register = (on, options) => {
  const signalDir = String(options.signalDir ?? '')
  const switchesFile = String(options.switchesFile ?? '')
  const bin = String(options.hunkyardBin || 'hunkyard')

  on('session.start', async ($, e, next) => {
    await readSwitches($, switchesFile)
    await announceAnimation($)
    const started = await next(e)
    await startYard($)
    await registerToolsCommand($)
    // Not awaited: a due check reaches the network.
    void checkForUpdates($, bin)
    return started
  })
  on('classic.UserPromptSubmit', async ($, e, next) => {
    await readSwitches($, switchesFile)
    void checkForUpdates($, bin)
    const result = await next(e)
    await playSignal($, signalDir, e.session_id)
    return result
  })

  addStatuslineAnimation(on, signalDir)
  addCopyButton(on)
  addUpdateNotice(on)
  addDashboard(on, bin, switchesFile)
  addYardHooks(on, options)
}
