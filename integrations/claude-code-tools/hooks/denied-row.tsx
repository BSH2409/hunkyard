import type { EngineInterface, RenderInput } from 'claude-code'

import { runHunkyard } from './hunkyard'

/** `id` is missing where nobody can allow the call. */
export type Denial = { id?: string; reason: string }

const ALLOW_TIMEOUT_MS = 10_000

const answers = new Map<string, { isAllowed: boolean; text: string }>()

/** Resolves to why it failed, or to an empty string. */
export async function grantCall($: EngineInterface, bin: string, id: string) {
  return (await runHunkyard($, bin, ['tools', 'allow', id], ALLOW_TIMEOUT_MS)).failure
}

export async function allowAndAskToRepeat($: EngineInterface, bin: string, toolUseId: string, id: string) {
  const failure = await grantCall($, bin, id)
  answers.set(toolUseId, failure ? { isAllowed: false, text: failure } : { isAllowed: true, text: 'allowed once' })
  $.ui.invalidate('ui.render')
  if (failure) return
  // Not awaited: the prompt waits for the running turn. The box is left alone, as it can hold a draft.
  void $.prompt.submit({ text: 'I allowed the blocked call once. Repeat it exactly as it was.', consent: 'Pressed "allow once" under the blocked call' }).catch(() => {})
}

/** Drawn under a tool call: the user's way to let it through. The call's own error says why it was blocked. */
export function DeniedRow($: EngineInterface, e: RenderInput<'ToolUse'>, bin: string, { id }: Denial) {
  const { Box, Button, Text } = $.ui.resolve(e)
  const toolUseId = e.props.tool_use_id
  const answer = answers.get(toolUseId)
  return (
    <Box flexDirection="column">
      {answer && <Text color={answer.isAllowed ? 'success' : 'error'}>{answer.text}</Text>}
      {id && !answer?.isAllowed && <Button key="allow-once" variant="primary" label="allow once" onPress={() => allowAndAskToRepeat($, bin, toolUseId, id)} />}
    </Box>
  )
}
