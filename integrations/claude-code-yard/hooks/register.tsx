import { atom, read, update } from 'claude-code'
import type { EngineInterface, ProcessRunResult, Register } from 'claude-code'

import type { Inventory, KeyEntry, Op, YardProps } from '../types'
import { EMPTY_INVENTORY, argvOf, askPromptOf, errorLinesOf, initialView, linesOf, parseInventory, reconcile, reduceKey } from './model'

type $ = EngineInterface

const PANE = 'hunkyard-yard'

const CLI_NOT_FOUND = "hunkyard CLI not found (set hunkyardBin in the plugin's options)"
const ASK_GONE = 'This inbox item is gone; press r to reload.'
const ASKED = 'Asked Claude about this inbox item.'

const inventoryA = atom({ plugin: 'hunkyard-yard', key: 'inventory' } as const, EMPTY_INVENTORY)
const viewA = atom({ plugin: 'hunkyard-yard', key: 'view' } as const, initialView())
const isOpenA = atom({ plugin: 'hunkyard-yard', key: 'isOpen' } as const, false)
const errorA = atom({ plugin: 'hunkyard-yard', key: 'error' } as const, null as string | null)
const keySeqA = atom({ plugin: 'hunkyard-yard', key: 'keySeq' } as const, 0)

let hunkyardBin = 'hunkyard'

// Keys, commands and loads run one at a time in the order they arrived, so a
// key never meets an inventory older than the command before it.
let queue: Promise<void> = Promise.resolve()

function serially(work: () => Promise<void>): Promise<void> {
  const turn = queue.then(work)
  queue = turn.catch(() => {})
  return turn
}

const FIRST_LINE_MAX = 200

/** The first line of a command's output, cut short: a failed list can print a whole inventory on one line. */
const firstLine = (text: string) => [...(text.trim().split('\n')[0]?.trim() ?? '')].slice(0, FIRST_LINE_MAX).join('')

/** `hunkyard preferences <argv> --json`; rejects when hunkyard cannot start. */
function preferences($: $, argv: string[]): Promise<ProcessRunResult> {
  return $.process.run([hunkyardBin, 'preferences', ...argv, '--json'])
}

async function load($: $) {
  let run: ProcessRunResult
  try {
    run = await preferences($, ['list'])
  } catch {
    await update($, errorA, () => CLI_NOT_FOUND)
    return
  }
  const inventory = parseInventory(run.stdout)
  if (!inventory) {
    const why = firstLine(run.stderr) || firstLine(run.stdout)
    await update($, errorA, () => `hunkyard preferences list failed${why ? `: ${why}` : ''}`)
    return
  }
  await update($, inventoryA, () => inventory)
  await update($, viewA, view => reconcile(view, inventory))
  await update($, errorA, () => null)
}

/** The sentence a command's reply refuses with, a failure's own, or '' when it ran. */
function refusalOf(verb: string, run: ProcessRunResult): string {
  let reply: unknown
  try {
    reply = JSON.parse(run.stdout)
  } catch {
    reply = null
  }
  const { status, error } = (typeof reply === 'object' && reply !== null ? reply : {}) as { status?: unknown; error?: unknown }
  if (status === 'rejected' && typeof error === 'string' && error !== '') return error
  if (run.exitCode === 0) return ''
  const why = firstLine(run.stderr)
  return `hunkyard preferences ${verb} failed${why ? `: ${why}` : ''}`
}

async function runOp($: $, op: Exclude<Op, { type: 'ask' | 'reload' }>) {
  const argv = argvOf(op)
  let run: ProcessRunResult
  try {
    run = await preferences($, argv)
  } catch {
    await update($, errorA, () => CLI_NOT_FOUND)
    return
  }
  const refusal = refusalOf(argv[0]!, run)
  if (refusal) {
    $.ui.toast(refusal)
  }
  await load($)
}

function ask($: $, inventory: Inventory, suggestionKey: string) {
  const text = askPromptOf(inventory, suggestionKey)
  if (!text) {
    $.ui.toast(ASK_GONE)
    return
  }
  // Not awaited: a prompt submitted mid-turn may wait for that turn, whose
  // turn.complete reload waits behind this key.
  void $.prompt.submit({ text, asUser: true }).then(
    () => $.ui.toast(ASKED),
    () => $.ui.toast('Could not ask Claude about this inbox item.'),
  )
}

/** The well-formed entries of a `{ type: 'keys', keys }` post, in sequence order; [] for any other post. */
function keyEntriesOf(data: unknown): KeyEntry[] {
  const { type, keys } = (typeof data === 'object' && data !== null ? data : {}) as { type?: unknown; keys?: unknown }
  if (type !== 'keys' || !Array.isArray(keys)) {
    return []
  }
  return keys
    .filter((entry): entry is KeyEntry => {
      const { seq, key } = (typeof entry === 'object' && entry !== null ? entry : {}) as { seq?: unknown; key?: unknown }
      return Number.isSafeInteger(seq) && (seq as number) > 0 && typeof key === 'string' && key !== ''
    })
    .map(({ seq, key }) => ({ seq, key }))
    .sort((a, b) => a.seq - b.seq)
    .filter((entry, at, sorted) => at === 0 || sorted[at - 1]!.seq !== entry.seq)
}

async function onKey($: $, key: string) {
  // With no inventory read, only a reload means anything.
  if ((await read($, errorA)) !== null) {
    if (key === 'r') {
      await load($)
    }
    return
  }
  const inventory = await read($, inventoryA)
  const { view, op } = reduceKey(await read($, viewA), inventory, key)
  await update($, viewA, () => view)
  if (!op) {
    return
  }
  if (op.type === 'reload') {
    await load($)
  } else if (op.type === 'ask') {
    ask($, inventory, op.key)
  } else {
    await runOp($, op)
  }
}

export const register: Register = (on, options) => {
  hunkyardBin = typeof options.hunkyardBin === 'string' && options.hunkyardBin !== '' ? options.hunkyardBin : 'hunkyard'

  on('session.start', async ($, e, next) => {
    const started = await next(e)
    await $.command.register({
      name: 'yard',
      description: 'hunkyard: curate your preference rules in a pane',
      argumentHint: '[close]',
      immediate: true,
    })
    return started
  })

  on('command.run', { command: 'yard' }, async ($, e) => {
    const word = e.args.trim()
    if (word === 'close') {
      await $.ui.close({ id: PANE })
      return { text: 'Yard pane closed.' }
    }
    if (word !== '') {
      return { text: `Unknown /yard argument "${word}". Use /yard or /yard close.` }
    }
    await serially(() => load($))
    await update($, isOpenA, () => true)
    await $.ui.open({ id: PANE, title: 'Yard', focus: true, rows: 30 })
    return { text: 'Yard pane open. Click it to give it the keys.' }
  })

  on('ui.close', { id: PANE }, async ($, e, next) => {
    await update($, isOpenA, () => false)
    return next(e)
  })

  on('turn.complete', async ($, e, next) => {
    const done = await next(e)
    if (!e.agentId && (await read($, isOpenA))) {
      await serially(() => load($))
    }
    return done
  })

  on('ui.message', { requestId: PANE }, async ($, e) => {
    const entries = keyEntriesOf(e.data)
    if (entries.length === 0) {
      return {}
    }
    // Acknowledged on receipt, before the keys run, so a slow command does not
    // hold the client's resends. update retries on a concurrent write, and the
    // run that lands decides which entries are new.
    let fresh: KeyEntry[] = []
    await update($, keySeqA, seen => {
      fresh = entries.filter(entry => entry.seq > seen)
      return Math.max(seen, entries.at(-1)!.seq)
    })
    await Promise.all(fresh.map(entry => serially(() => onKey($, entry.key))))
    return {}
  })

  on('ui.render', { component: 'Pane', requestId: PANE }, async ($, e) => {
    if (e.surface === 'mobile' || e.surface === 'vscode') {
      const { Text } = $.ui.resolve(e)
      return <Text dimColor>The Yard needs the terminal or the desktop app.</Text>
    }
    const { Client } = $.ui.resolve(e)
    const columns = Math.max(1, e.props.bodyColumns)
    const rows = Math.max(1, e.props.scroll.bodyRows)
    const error = await read($, errorA)
    const view = await read($, viewA)
    // Escape gives the keys back to the prompt, so a form gets a cancel button on its own row.
    const canCancel = error === null && view.form !== null && rows > 1
    const lines = error !== null ? errorLinesOf(error, columns, rows) : linesOf(view, await read($, inventoryA), columns, canCancel ? rows - 1 : rows)
    const props: YardProps = { lines, canCancel, ackSeq: await read($, keySeqA) }
    return <Client key="yard" module="./client.tsx" props={props} width={columns} height={rows} />
  })
}
