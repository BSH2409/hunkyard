import type { ClientKeyEvent, ClientSurface } from 'claude-code'

import type { KeyEntry, YardProps } from '../types'

// The Yard pane's region. It draws the lines the hooks module computed and
// posts each key, named as the model's KeyName names it; the hooks module
// owns the view and the inventory.
//
// A post reaches the hooks module once per frame at most, and a later post
// replaces one not yet delivered. So every post carries every key not yet
// acknowledged, numbered; the hooks module applies the numbers it has not
// seen and hands back the highest as `ackSeq`.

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
  // Escape gives the keys back to the prompt and never arrives, so ctrl+g leaves a form.
  if (event.ctrl && !event.meta && key === 'g') return 'esc'
  if (event.ctrl || event.meta || key === '') return null
  if (NAMED[key]) return NAMED[key]
  if (IGNORED.test(key)) return null
  if ([...key].length === 1) return CONTROL[key] ?? (/\p{C}/u.test(key) ? null : key)
  // Anything longer is pasted text, posted whole so it never runs as keys.
  return key
}

type Outbox = { pending: KeyEntry[]; nextSeq: number }

// Each instance's keys not yet acknowledged, by its surface (the same object
// on every call). Kept here, not in setState: a setState made while drawing
// is ignored, and two keys inside one frame must both see the first's entry.
const outboxes = new WeakMap<ClientSurface, Outbox>()

/** The instance's outbox with what props acknowledge dropped; a new instance numbers on from ackSeq. */
function outboxOf(surface: ClientSurface, ackSeq: number): Outbox {
  const outbox = outboxes.get(surface) ?? { pending: [], nextSeq: ackSeq + 1 }
  outbox.pending = outbox.pending.filter(entry => entry.seq > ackSeq)
  outbox.nextSeq = Math.max(outbox.nextSeq, ackSeq + 1)
  outboxes.set(surface, outbox)
  return outbox
}

export default function Yard(props: YardProps, surface: ClientSurface) {
  const { Box, Text, Button } = surface.elements
  const outbox = outboxOf(surface, props.ackSeq)
  const send = (key: string) => {
    outbox.pending.push({ seq: outbox.nextSeq, key })
    outbox.nextSeq += 1
    surface.post({ type: 'keys', keys: outbox.pending.map(entry => ({ ...entry })) })
  }
  surface.onKey(event => {
    const key = keyNameOf(event)
    if (key !== null) send(key)
  })
  return (
    <Box flexDirection="column">
      {props.lines.map(line => (
        <Text inverse={line.tone === 'cursor'} dimColor={line.tone === 'dim'} wrap="truncate-end">
          {line.text === '' ? ' ' : line.text}
        </Text>
      ))}
      {props.canCancel ? <Button key="cancel" label="cancel" dimColor onPress={() => send('esc')} /> : null}
    </Box>
  )
}
