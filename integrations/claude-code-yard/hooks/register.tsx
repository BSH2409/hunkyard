import { atom, read, update } from 'claude-code'
import type { EngineInterface, ProcessRunResult, Register } from 'claude-code'

import type { InputEntry, Inventory, Op, ViewState, YardProps } from '../types'
import {
  EMPTY_INVENTORY,
  argvOf,
  askPromptOf,
  clicked,
  errorLinesOf,
  initialView,
  linesOf,
  parseInventory,
  polishPromptOf,
  reconcile,
  reduceKey,
  scrolled,
} from './model'

type $ = EngineInterface

const PANE = 'hunkyard-yard'

const CLI_NOT_FOUND = "hunkyard CLI not found (set hunkyardBin in the plugin's options)"
const ASK_GONE = 'This inbox item is gone; press r to reload.'
const ASKED = 'Asked Claude about this inbox item.'
const ASK_FAILED = 'Could not ask Claude about this inbox item.'
const NOTHING_TO_POLISH = 'No rules of your own to polish here.'
const ASKED_TO_POLISH = 'Asked Claude to polish these rules.'
const POLISH_FAILED = 'Could not ask Claude to polish these rules.'

const inventoryA = atom({ plugin: 'hunkyard-yard', key: 'inventory' } as const, EMPTY_INVENTORY)
const viewA = atom({ plugin: 'hunkyard-yard', key: 'view' } as const, initialView(), { shape: 'view-3' })
const isOpenA = atom({ plugin: 'hunkyard-yard', key: 'isOpen' } as const, false)
const errorA = atom({ plugin: 'hunkyard-yard', key: 'error' } as const, null as string | null)
const keySeqA = atom({ plugin: 'hunkyard-yard', key: 'keySeq' } as const, 0)

let hunkyardBin = 'hunkyard'

// The size the pane's lines were last drawn at: a click or a notch of the
// wheel means what is drawn on that cell of the screen the person saw.
let drawn = { columns: 0, rows: 0 }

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

async function runOp($: $, op: Exclude<Op, { type: 'ask' | 'polish' | 'reload' }>) {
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

/** Submits text as the person's prompt and toasts asked, or failed; without text it toasts why there is nothing to ask. */
function ask($: $, text: string, nothing: string, asked: string, failed: string) {
  if (!text) {
    $.ui.toast(nothing)
    return
  }
  // Not awaited: a prompt submitted mid-turn may wait for that turn, whose
  // turn.complete reload waits behind this key.
  void $.prompt.submit({ text, asUser: true }).then(
    () => $.ui.toast(asked),
    () => $.ui.toast(failed),
  )
}

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)

const isCell = (value: unknown): value is number => Number.isSafeInteger(value) && (value as number) >= 0

/** One entry of a post as InputEntry spells it, or null for anything else. */
function inputOf(entry: unknown): InputEntry | null {
  if (!isRecord(entry) || !Number.isSafeInteger(entry.seq) || (entry.seq as number) <= 0) {
    return null
  }
  const seq = entry.seq as number
  const { key, click } = entry
  if (typeof key === 'string' && key !== '' && click === undefined) {
    return { seq, key }
  }
  if (key === undefined && isRecord(click) && isCell(click.x) && isCell(click.y)) {
    return { seq, click: { x: click.x, y: click.y } }
  }
  return null
}

/** The well-formed entries of a `{ type: 'keys', keys }` post, in sequence order; [] for any other post. */
function inputEntriesOf(data: unknown): InputEntry[] {
  if (!isRecord(data) || data.type !== 'keys' || !Array.isArray(data.keys)) {
    return []
  }
  return data.keys
    .map(inputOf)
    .filter((entry): entry is InputEntry => entry !== null)
    .sort((a, b) => a.seq - b.seq)
    .filter((entry, at, sorted) => at === 0 || sorted[at - 1]!.seq !== entry.seq)
}

/** Applies what decide makes of the view and runs the operation it decided. */
async function apply($: $, decide: (view: ViewState, inventory: Inventory) => { view: ViewState; op: Op | null }) {
  const inventory = await read($, inventoryA)
  const { view, op } = decide(await read($, viewA), inventory)
  await update($, viewA, () => view)
  if (!op) {
    return
  }
  if (op.type === 'reload') {
    await load($)
  } else if (op.type === 'ask') {
    ask($, askPromptOf(inventory, op.key), ASK_GONE, ASKED, ASK_FAILED)
  } else if (op.type === 'polish') {
    ask($, polishPromptOf(inventory, op.scope), NOTHING_TO_POLISH, ASKED_TO_POLISH, POLISH_FAILED)
  } else {
    await runOp($, op)
  }
}

async function onInput($: $, entry: InputEntry) {
  // With no inventory read, only a reload means anything.
  if ((await read($, errorA)) !== null) {
    if ('key' in entry && entry.key === 'r') {
      await load($)
    }
    return
  }
  if ('key' in entry) {
    await apply($, (view, inventory) => reduceKey(view, inventory, entry.key))
    return
  }
  const { columns, rows } = drawn
  await apply($, (view, inventory) => clicked(view, inventory, entry.click.x, entry.click.y, columns, rows))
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
    const entries = inputEntriesOf(e.data)
    if (entries.length === 0) {
      return {}
    }
    // Acknowledged on receipt, before the entries run, so a slow command does
    // not hold the client's resends. update retries on a concurrent write, and
    // the run that lands decides which entries are new.
    let fresh: InputEntry[] = []
    await update($, keySeqA, seen => {
      fresh = entries.filter(entry => entry.seq > seen)
      return Math.max(seen, entries.at(-1)!.seq)
    })
    await Promise.all(fresh.map(entry => serially(() => onInput($, entry))))
    return {}
  })

  // The wheel over the pane. The lines always fit the body, so the window
  // never moves: a notch over the list moves the selection instead, in turn
  // with the keys and clicks before it.
  on('ui.scroll', { requestId: PANE }, async ($, e) => {
    const { pointer, by } = e
    const delta = Math.trunc(by)
    if (pointer && e.origin.kind === 'person' && delta !== 0) {
      await serially(async () => {
        if ((await read($, errorA)) === null) {
          const { columns, rows } = drawn
          await apply($, (view, inventory) => scrolled(view, inventory, pointer.column, pointer.row, delta, columns, rows))
        }
      })
    }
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
    // Escape gives the keys back to the prompt, so whatever Escape leaves gets a button on its own row.
    const escapeButton = error !== null || rows <= 1 ? null : view.form !== null ? 'cancel' : view.mode === 'menu' || view.mode === 'help' ? 'close' : null
    const lineRows = escapeButton ? rows - 1 : rows
    drawn = { columns, rows: lineRows }
    const lines = error !== null ? errorLinesOf(error, columns, rows) : linesOf(view, await read($, inventoryA), columns, lineRows)
    const props: YardProps = { lines, escapeButton, ackSeq: await read($, keySeqA) }
    return <Client key="yard" module="./client.tsx" props={props} width={columns} height={rows} />
  })
}
