import type { EngineInterface, RenderInput } from 'claude-code'

import { isRecord, runHunkyard } from './hunkyard'
import type { UndoEntry } from './tool-hooks'

const RESTORE_TIMEOUT_MS = 2 * 60_000
const NAMED_FILES = 3

type Progress = { step: 'asking' | 'restoring' } | { step: 'restored' | 'refused'; text: string }

/** Overlapping commands share an entry, and so what became of it. */
const progressByEntry = new Map<string, Progress>()

const fileCount = (count: number) => `${count} ${count === 1 ? 'file' : 'files'}`

function setProgress($: EngineInterface, id: string, progress?: Progress) {
  if (progress) progressByEntry.set(id, progress)
  else progressByEntry.delete(id)
  $.ui.invalidate('ui.render')
}

/** Names a few of the files that hunkyard undo lists in full. */
function refusal(reply: unknown, failure: string) {
  const changed = isRecord(reply) && Array.isArray(reply.changed_since) ? reply.changed_since.map(String) : []
  if (changed.length <= NAMED_FILES) return failure
  return `${changed.slice(0, NAMED_FILES).join(', ')} and ${changed.length - NAMED_FILES} more changed since`
}

async function restore($: EngineInterface, bin: string, id: string) {
  if (progressByEntry.get(id)?.step !== 'asking') return
  setProgress($, id, { step: 'restoring' })
  const { failure, reply } = await runHunkyard($, bin, ['undo', id, '--yes', '--json'], RESTORE_TIMEOUT_MS)
  const restored = isRecord(reply) && typeof reply.restored === 'number' ? reply.restored : 0
  setProgress($, id, failure ? { step: 'refused', text: `Not restored: ${refusal(reply, failure)}` } : { step: 'restored', text: `${fileCount(restored)} restored` })
}

/** Drawn under a tool call: what a command changed. */
export function UndoRow($: EngineInterface, e: RenderInput<'ToolUse'>, bin: string, entry: UndoEntry) {
  const { Box, Button, Text } = $.ui.resolve(e)
  const progress = progressByEntry.get(entry.id)
  switch (progress?.step) {
    case 'restoring':
      return <Text dimColor>Restoring…</Text>
    case 'restored':
      return <Text color="success">{progress.text}</Text>
    case 'refused':
      return <Text color="error">{progress.text}</Text>
    case 'asking':
      return (
        <Box flexDirection="row" gap={2}>
          <Text>{`Restore ${fileCount(entry.files)}?`}</Text>
          <Button key="restore" variant="primary" label="restore" onPress={() => restore($, bin, entry.id)} />
          <Button key="keep" label="keep" onPress={() => setProgress($, entry.id)} />
        </Box>
      )
    default:
      return (
        <Box flexDirection="row" gap={2}>
          <Text dimColor>{`${fileCount(entry.files)} changed`}</Text>
          <Button key="undo" label="undo" onPress={() => setProgress($, entry.id, { step: 'asking' })} />
        </Box>
      )
  }
}
