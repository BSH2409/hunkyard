import type { ClientKeyEvent, ClientSurface } from 'claude-code'

import type { Line } from '../types'

// The Yard pane's region. It draws the lines the hooks module computed and
// posts each key, named as the model's KeyName names it; the hooks module
// owns the view and the inventory.

type Props = { lines: Line[]; canCancel: boolean }

/** Host key names the model knows under another name, or the same one. */
const NAMED: Record<string, string> = {
  up: 'up',
  down: 'down',
  pageup: 'pgup',
  pagedown: 'pgdn',
  home: 'home',
  end: 'end',
  return: 'enter',
  enter: 'enter',
  escape: 'esc',
  esc: 'esc',
  tab: 'tab',
  backspace: 'backspace',
  // Many terminals send the Backspace key as delete.
  delete: 'backspace',
  space: ' ',
}

const CONTROL: Record<string, string> = { '\r': 'enter', '\n': 'enter', '\t': 'tab', '\x7f': 'backspace', '\b': 'backspace' }

/** Host key names the model has no use for; passed on, they would read as pasted text. */
const IGNORED = /^(left|right|insert|f\d{1,2})$/

/** The model's name for a key, or null for a key the model takes no part in. */
function keyNameOf(event: ClientKeyEvent): string | null {
  const { key } = event
  if (event.ctrl || event.meta || key === '') return null
  if (NAMED[key]) return NAMED[key]
  if (IGNORED.test(key)) return null
  if ([...key].length === 1) return CONTROL[key] ?? (/\p{C}/u.test(key) ? null : key)
  // Anything longer is pasted text, posted whole so it never runs as keys.
  return key
}

export default function Yard(props: Props, surface: ClientSurface) {
  const { Box, Text, Button } = surface.elements
  surface.onKey(event => {
    const key = keyNameOf(event)
    if (key !== null) surface.post({ type: 'key', key })
  })
  return (
    <Box flexDirection="column">
      {props.lines.map(line => (
        <Text inverse={line.tone === 'cursor'} dimColor={line.tone === 'dim'} wrap="truncate-end">
          {line.text === '' ? ' ' : line.text}
        </Text>
      ))}
      {props.canCancel ? <Button key="cancel" label="cancel" dimColor onPress={() => surface.post({ type: 'key', key: 'esc' })} /> : null}
    </Box>
  )
}
