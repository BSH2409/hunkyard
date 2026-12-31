import type { EngineInterface, On } from 'claude-code'

import { openYard } from '../yard/hooks/register'
import { openDashboard } from './dashboard'
import { openHandoff } from './handoff'

/** The review skill's command: its own name, or the one the hunkyard plugin gives it. */
const SKILL_COMMANDS = ['hunkyard', 'hunkyard:hunkyard']

let ownsHunkyardCommand = false

/** `/hunkyard` belongs to the skill; where nobody installed that, this plugin adds the command. */
export async function registerHunkyardCommand($: EngineInterface) {
  const others = (await $.command.list()).filter(({ plugin }) => plugin !== 'hunkyard-tools')
  ownsHunkyardCommand = !others.some(({ name }) => SKILL_COMMANDS.includes(name))
  if (ownsHunkyardCommand) {
    await $.command.register({ name: 'hunkyard', description: "hunkyard: open Hunkyard's tools or the Yard, or hand off to Codex", argumentHint: 'tools | yard | handoff', immediate: true })
  }
}

export function addHunkyardCommand(on: On, bin: string) {
  for (const command of SKILL_COMMANDS) {
    on('command.run', { command }, async ($, e, next) => {
      const word = e.args.trim()
      if (word === 'yard') return openYard($)
      if (word === 'handoff') return openHandoff($, bin)
      if (word === 'tools') return openDashboard($, bin)
      return ownsHunkyardCommand ? { text: 'Use /hunkyard tools, /hunkyard yard or /hunkyard handoff.' } : next(e)
    })
  }
}
