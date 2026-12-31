import type { Register } from 'claude-code'

import { addYardHooks, startYard } from '../yard/hooks/register'
import { addHunkyardCommand, registerHunkyardCommand } from './command'
import { addCopyButton } from './copy-button'
import { addDashboard } from './dashboard'
import { addHandoffPane } from './handoff'
import { addNotifyInstructions, addPresence } from './notify'
import { addStatuslineAnimation, announceAnimation, playSignal } from './status-line'
import { readSwitches } from './switches'
import { addToolHooks } from './tool-hooks'
import { runTestsAfterTurn } from './turn-tests'
import { addUpdateNotice, checkForUpdates } from './updates'
import { addUsage, readUsage } from './usage'

export const register: Register = (on, options) => {
  const signalDir = String(options.signalDir ?? '')
  const switchesFile = String(options.switchesFile ?? '')
  const bin = String(options.hunkyardBin || 'hunkyard')

  on('session.start', async ($, e, next) => {
    await readSwitches($, switchesFile)
    await announceAnimation($)
    const started = await next(e)
    await readUsage($)
    await startYard($)
    await registerHunkyardCommand($)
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

  on('classic.Stop', async ($, e, next) => {
    const result = await next(e)
    await playSignal($, signalDir, e.session_id)
    if (result.block) return result
    const { continue: block, notice } = await runTestsAfterTurn($, bin, { session_id: e.session_id, cwd: e.cwd, stop_hook_active: e.stop_hook_active })
    if (notice) $.ui.toast(notice)
    return block ? { ...result, block } : result
  })

  addStatuslineAnimation(on, signalDir)
  addToolHooks(on, bin)
  addCopyButton(on)
  addUpdateNotice(on)
  addHunkyardCommand(on, bin)
  addDashboard(on, bin, switchesFile)
  addHandoffPane(on)
  addNotifyInstructions(on)
  addPresence(on)
  addYardHooks(on, options)
  addUsage(on)
}
