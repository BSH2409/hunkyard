import { atom, read, update } from 'claude-code'
import type { EngineInterface, ProcessRunResult, Register } from 'claude-code'

import type { BatchItem, CommandOp, InputEntry, Inventory, Job, Op, RunNow, Schedule, ViewState, YardProps } from '../types'
import {
  EMPTY_INVENTORY,
  argvOf,
  askPromptOf,
  batchFinished,
  batchItemDone,
  clicked,
  errorLinesOf,
  escapeButtonOf,
  initialView,
  linesOf,
  nextBatchItem,
  parseInventory,
  polishPromptOf,
  reconcile,
  reduceKey,
  scrolled,
  stoppedBatch,
} from './model'
import { bandOf, finishedOf, parseSchedule, settled, startReplyOf, tailOf, withStarted } from './schedule'

type $ = EngineInterface

const PANE = 'hunkyard-yard'

const CLI_NOT_FOUND = "hunkyard CLI not found (set hunkyardBin in the plugin's options)"
const ASK_GONE = 'This suggestion is gone; press r to reload.'
const ASKED = 'Asked Claude about this suggestion.'
const ASK_FAILED = 'Could not ask Claude about this suggestion.'
const ASK_ALL_GONE = 'These suggestions are gone; press r to reload.'
const askedAbout = (count: number) => `Asked Claude about these ${count} suggestions.`
const ASK_SEVERAL_FAILED = 'Could not ask Claude about these suggestions.'
const NOTHING_TO_POLISH = 'No rules of your own to polish here.'
const ASKED_TO_POLISH = 'Asked Claude to polish these rules.'
const POLISH_FAILED = 'Could not ask Claude to polish these rules.'

const inventoryA = atom({ plugin: 'hunkyard-yard', key: 'inventory' } as const, EMPTY_INVENTORY)
const viewA = atom({ plugin: 'hunkyard-yard', key: 'view' } as const, initialView(), { shape: 'view-5' })
const isOpenA = atom({ plugin: 'hunkyard-yard', key: 'isOpen' } as const, false)
const errorA = atom({ plugin: 'hunkyard-yard', key: 'error' } as const, null as string | null)
const keySeqA = atom({ plugin: 'hunkyard-yard', key: 'keySeq' } as const, 0)
const scheduleA = atom({ plugin: 'hunkyard-yard', key: 'schedule' } as const, null as Schedule | null)
const runNowA = atom({ plugin: 'hunkyard-yard', key: 'runNow' } as const, null as RunNow | null)

/** How often the schedule is read while nothing runs, and while a run started from the band goes on. */
const SCHEDULE_REFRESH_MS = 5 * 60_000
const RUN_WATCH_MS = 10_000

/** The same engine status line hunkyard installs already names maintenance and polish. */
const HUNKYARD_STATUS_LINE = /[◆◈] Hunkyard:/
const COLOURS = /\x1b\[[0-9;]*m/g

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

/** Runs op's command: '' when it ran, the sentence it was refused with, or null when hunkyard cannot start. */
async function runCommand($: $, op: CommandOp): Promise<string | null> {
  const argv = argvOf(op)
  try {
    return refusalOf(argv[0]!, await preferences($, argv))
  } catch {
    return null
  }
}

async function runOp($: $, op: CommandOp) {
  const refusal = await runCommand($, op)
  if (refusal === null) {
    await update($, errorA, () => CLI_NOT_FOUND)
    return
  }
  if (refusal) {
    $.ui.toast(refusal)
  }
  await load($)
}

/**
 * Reads when maintenance and polish run next, and settles a run started
 * from the band: once it is over, a toast says so. A status it cannot read
 * keeps the last schedule. It runs in the background, so it never rejects.
 */
async function refreshSchedule($: $) {
  try {
    const schedule = parseSchedule((await preferences($, ['status'])).stdout)
    if (!schedule) {
      return
    }
    await update($, scheduleA, () => schedule)
    const now = await $.clock.now()
    const ended: { job: Job | null } = { job: null }
    await update($, runNowA, started => {
      const next = settled(started, schedule, now)
      ended.job = started && !next ? started.job : null
      return next
    })
    if (ended.job) {
      $.ui.toast(finishedOf(ended.job))
    }
  } catch {
    // A hunkyard that cannot start, or a session going away.
  }
}

// Whether a watch reads the schedule every RUN_WATCH_MS until the run started from the band is over.
let isWatching = false

function watchRun($: $) {
  if (isWatching) {
    return
  }
  isWatching = true
  $.clock.after(RUN_WATCH_MS, () => {
    void refreshSchedule($).then(async () => {
      isWatching = false
      if (await read($, runNowA)) {
        watchRun($)
      }
    })
  })
}

/** Starts job in the background from the band; refuses with a toast while one runs or when hunkyard says no. */
async function runNow($: $, job: Job) {
  if (await read($, runNowA)) {
    return
  }
  let run: ProcessRunResult
  try {
    run = await preferences($, ['maintain', '--auto', '--background', ...(job === 'polish' ? ['--polish-now'] : [])])
  } catch {
    $.ui.toast(CLI_NOT_FOUND)
    return
  }
  const reply = startReplyOf(job, run.stdout)
  $.ui.toast(reply.message)
  if (!reply.isStarted) {
    return
  }
  const at = await $.clock.now()
  await update($, runNowA, () => ({ job, at, isSeen: false }))
  watchRun($)
}

// Whether this module is running the batch the view holds. The view
// outlives a reload of the module; this does not, so a batch a reload cut
// short runs on at the next input or /yard.
let isBatchRunning = false

/**
 * Runs the batch's next item, one turn of the queue each, so the keys that
 * arrive meanwhile take their turn between items: every key but esc does
 * nothing, and esc stops the batch after the item running. A refusal is
 * counted and the batch goes on; a hunkyard that cannot start stops it.
 * Once the items are done the inventory is read again, once.
 */
async function batchStep($: $) {
  const taken: { item: BatchItem | null } = { item: null }
  await update($, viewA, view => {
    const next = nextBatchItem(view)
    taken.item = next.item
    return next.view
  })
  const { item } = taken
  if (!item) {
    await load($)
    await update($, viewA, current => batchFinished(current))
    isBatchRunning = false
    return
  }
  const refusal = await runCommand($, item.op)
  if (refusal === null) {
    $.ui.toast(CLI_NOT_FOUND)
    await update($, viewA, current => stoppedBatch(current, current.message))
  }
  await update($, viewA, current => batchItemDone(current, refusal ?? CLI_NOT_FOUND))
  void serially(() => batchStep($))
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

/** Applies what decide makes of the view, runs the operation it decided, and starts the batch it began. */
async function apply($: $, decide: (view: ViewState, inventory: Inventory) => { view: ViewState; op: Op | null }) {
  const inventory = await read($, inventoryA)
  // Decided inside update, which writes only over the view it read: a batch
  // step may have written the view since this input arrived.
  const decided: { op: Op | null } = { op: null }
  const view = await update($, viewA, current => {
    const next = decide(current, inventory)
    decided.op = next.op
    return next.view
  })
  const { op } = decided
  if (view.batch && !isBatchRunning) {
    isBatchRunning = true
    void serially(() => batchStep($))
  }
  if (!op) {
    return
  }
  if (op.type === 'reload') {
    await load($)
  } else if (op.type === 'ask' && op.keys.length > 1) {
    ask($, askPromptOf(inventory, ...op.keys), ASK_ALL_GONE, askedAbout(op.keys.length), ASK_SEVERAL_FAILED)
  } else if (op.type === 'ask') {
    ask($, askPromptOf(inventory, ...op.keys), ASK_GONE, ASKED, ASK_FAILED)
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
    void refreshSchedule($)
    $.clock.every(SCHEDULE_REFRESH_MS, () => void refreshSchedule($))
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
    // A batch a reload of this module cut short runs on.
    await serially(() => apply($, view => ({ view, op: null })))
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
    if (!e.agentId) {
      void refreshSchedule($)
    }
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
    // Escape gives the keys back to the prompt, so whatever Escape does gets a button on its own row.
    const escapeButton = error !== null || rows <= 1 ? null : escapeButtonOf(view)
    const lineRows = escapeButton ? rows - 1 : rows
    drawn = { columns, rows: lineRows }
    const lines = error !== null ? errorLinesOf(error, columns, rows) : linesOf(view, await read($, inventoryA), columns, lineRows)
    const props: YardProps = { lines, escapeButton, ackSeq: await read($, keySeqA) }
    return <Client key="yard" module="./client.tsx" props={props} width={columns} height={rows} />
  })

  // The status line's dim tail, after whatever the person's status command printed.
  on('ui.render', { component: 'StatusLine' }, async ($, e, next) => {
    const schedule = await read($, scheduleA)
    const tail = schedule ? tailOf(withStarted(schedule, await read($, runNowA))) : ''
    const text = e.props.text?.trimEnd() ?? ''
    if (!tail || HUNKYARD_STATUS_LINE.test(text.replace(COLOURS, ''))) {
      return next(e)
    }
    const dim = `\x1b[2m${tail}\x1b[22m`
    return next({ ...e, props: { ...e.props, text: text ? `${text} · ${dim}` : dim } })
  })

  // The band above the prompt, while there is maintenance or polish to start or one runs.
  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    const schedule = await read($, scheduleA)
    const band = e.props.hasSurvey || !schedule ? null : bandOf(withStarted(schedule, await read($, runNowA)))
    if (!band) {
      return next(e)
    }
    const { Box, Button, Text } = $.ui.resolve(e)
    return (
      <Box flexDirection="row" gap={2}>
        <Text color="magenta">preferences</Text>
        <Text dimColor>{band.text}</Text>
        {band.running ? (
          <Text dimColor>{band.running} running…</Text>
        ) : (
          <Box flexDirection="row" gap={2}>
            <Button key="band-maintain" hotkey="m" label="maintain now" onPress={() => void runNow($, 'maintenance')} />
            <Button key="band-polish" hotkey="p" label="polish now" onPress={() => void runNow($, 'polish')} />
          </Box>
        )}
      </Box>
    )
  })
}
