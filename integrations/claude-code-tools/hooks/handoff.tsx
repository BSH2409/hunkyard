import type { EngineInterface, On } from 'claude-code'

import { isRecord } from '../yard/hooks/json'
import { CopyButton } from './copy-button'
import { runHunkyard } from './hunkyard'
import { isOn } from './switches'

const PANE = 'hunkyard-tools-handoff'
/** A session file can hold hundreds of megabytes. */
const TIMEOUT_MS = 60_000

let command = ''

export async function openHandoff($: EngineInterface, bin: string) {
  if (!isOn('handoff')) return { text: 'Switch Handoff on in /hunkyard tools.' }
  const { failure, reply } = await runHunkyard($, bin, ['handoff', await $.session.id(), '--json'], TIMEOUT_MS)
  if (failure) return { text: failure }
  if (!isRecord(reply) || typeof reply.command !== 'string') return { text: 'hunkyard handoff gave no command.' }
  command = reply.command
  await $.ui.open({ id: PANE, title: 'Handoff', focus: true, rows: 6 })
  $.ui.invalidate('ui.render')
  return { text: 'Handoff to Codex is ready.' }
}

export function addHandoffPane(on: On) {
  on('ui.render', { component: 'Pane', requestId: PANE }, ($, e) => {
    const { Box, Text } = $.ui.resolve(e)
    return (
      <Box flexDirection="column">
        <Text>Handoff to Codex is ready</Text>
        <Text>{command}</Text>
        {CopyButton($, e, command)}
      </Box>
    )
  })
}
