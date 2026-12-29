import type { EngineInterface, On, RenderInput } from 'claude-code'

import { isOn } from './switches'

const SHOWN_MS = 2000

const outcomes = new Map<string, { isCopied: boolean; text: string }>()

async function copy($: EngineInterface, id: string, press: { source: string; surface: string }) {
  const result = await $.ui.copy({ text: press.source, surface: press.surface as never })
  const outcome = result.isCopied ? { isCopied: true, text: 'copied' } : { isCopied: false, text: `not copied: ${result.reason}` }
  outcomes.set(id, outcome)
  $.ui.invalidate('ui.render')
  $.clock.after(SHOWN_MS, () => {
    if (outcomes.get(id) !== outcome) return
    outcomes.delete(id)
    $.ui.invalidate('ui.render')
  })
}

/** What the last press did replaces the button for a moment. */
export function CopyButton($: EngineInterface, e: RenderInput<'CodeBlock'> | RenderInput<'Pane'>, source: string) {
  const { Button, Text } = $.ui.resolve(e)
  const outcome = outcomes.get(e.requestId)
  if (outcome) return <Text color={outcome.isCopied ? 'success' : 'error'}>{outcome.text}</Text>
  return <Button key="copy" variant="primary" label="copy" onPress={press => copy($, e.requestId, { source, surface: press.surface })} />
}

export function addCopyButton(on: On) {
  on('ui.render', { component: 'CodeBlock' }, async ($, e, next) => {
    const drawn = await next(e)
    const { source, isClosed } = e.props
    if (!isOn('copy') || !isClosed || source === '') return drawn
    const { Box } = $.ui.resolve(e)
    return (
      <Box flexDirection="column">
        {drawn}
        {CopyButton($, e, source)}
      </Box>
    )
  })
}
