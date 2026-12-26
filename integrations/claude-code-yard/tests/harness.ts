// What the harness tests share: the pane's mount, an inventory, and a world
// that stands for the engine.

import type { JsonValue, On, RenderPropsOf } from 'claude-code'
import { mock } from 'claude-code/testing'

import type { Schedule } from '../types'

export const PANE_PROPS: RenderPropsOf['Pane'] = {
  title: 'Yard',
  isFocused: true,
  bodyColumns: 48,
  placement: 'dock',
  scroll: { offset: 0, bodyRows: 30 },
  view: {},
}

export const MOUNT = {
  plugin: 'hunkyard-yard',
  surface: 'terminal',
  component: 'Pane',
  requestId: 'hunkyard-yard',
  props: PANE_PROPS,
  viewport: { columns: 160, rows: 40 },
} as const

export const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const

export const TURN = { answer: '', durationMs: 1, isAborted: false, turnId: 't-1', reason: 'answer' } as const

export const yard = (args = '') => ({ command: 'yard', args, origin: { kind: 'composer' }, presentation: { isFullscreen: true, columns: 160 } }) as const

export const RULE = {
  origin: 'user',
  scope_kind: 'global',
  surfaces: ['testing'],
  is_pinned: false,
  is_accepted: false,
  is_editable: true,
  observations: 2,
  sessions: 1,
  repositories: 1,
  explicit: 0,
  examples: [],
  conflicts_with: [],
  guard_ids: [],
  created_at: '2026-10-01T00:00:00Z',
  updated_at: '2026-10-01T00:00:00Z',
}

// The Rules tab lists rule_cand first; the suggestions opens on the duplicate.
export const INVENTORY = {
  generation_id: 'g-1',
  rules: [
    { ...RULE, id: 'rule_cand', directive: 'Name test helpers after what they check.', status: 'candidate' },
    { ...RULE, id: 'rule_dup1', directive: 'Keep test files out of commits.', status: 'active' },
    { ...RULE, id: 'rule_dup2', directive: 'Leave test files out of commits.', status: 'candidate' },
  ],
  observations: [],
  suggestions: [
    {
      kind: 'duplicate',
      key: 'duplicate:1',
      rule_ids: ['rule_dup1', 'rule_dup2'],
      retain_id: 'rule_dup1',
      scope_kind: 'global',
      reason: 'These 2 rules have similar directives: merge them or keep them separate.',
    },
    { kind: 'stale_candidate', key: 'stale_candidate:1', rule_ids: ['rule_cand'], reason: 'Untouched for 31 days.', age_days: 31 },
  ],
  repositories: [],
  surfaces: ['naming', 'testing'],
  core_load: [],
}

export type Reply = { exitCode: number; stdout: string; stderr?: string }

export const LISTED: Reply = { exitCode: 0, stdout: JSON.stringify(INVENTORY) }
export const DONE: Reply = { exitCode: 0, stdout: JSON.stringify({ status: 'success', action: 'accepted', rule_id: 'rule_cand', generation_id: 'g-2' }) }

/** A `status --json` schedule: no host, nothing pending, so neither the status line nor the band says anything. */
export const QUIET: Schedule = { pending: 0, maintenance: { state: 'off', next: 'off' }, polish: { state: 'off', next: 'off' } }

export const statusOf = (schedule: Schedule): Reply => ({ exitCode: 0, stdout: JSON.stringify({ status: 'ok', schedule }) })

/**
 * Stands for the engine: answers hunkyard runs with reply, or refuses to
 * start them with 'missing'. The schedule reads (`status --json`) are
 * answered with status and kept apart in statusRuns, as the pane's tests
 * count only the pane's runs.
 */
export function world(
  on: On,
  reply: (argv: readonly string[]) => Reply | 'missing' | Promise<Reply> = argv => (argv[2] === 'list' ? LISTED : DONE),
  status: () => Reply = () => statusOf(QUIET),
) {
  const runs: string[][] = []
  const statusRuns: string[][] = []
  const toasts: string[] = []
  const submitted: string[] = []
  const clock = mock.clock(on)
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('command.register', ($, e) => ({ value: { command: e.name } }))
  on('process.run', async ($, e) => {
    if (e.argv[2] === 'status') {
      statusRuns.push([...e.argv])
      const answer = status()
      return { value: { exitCode: answer.exitCode, stdout: answer.stdout, stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }
    }
    runs.push([...e.argv])
    const answer = await reply(e.argv)
    if (answer === 'missing') return { deny: 'no such file or directory' }
    return { value: { exitCode: answer.exitCode, stdout: answer.stdout, stderr: answer.stderr ?? '', isStdoutTruncated: false, isStderrTruncated: false } }
  })
  on('ui.open', () => ({ value: { isPlaced: true } }))
  on('ui.close', () => ({ value: undefined }))
  on('ui.toast', ($, e) => {
    toasts.push(e.text)
    return { value: undefined }
  })
  on('prompt.submit', ($, e) => {
    submitted.push(e.text)
    return { text: e.text }
  })
  on('turn.complete', () => ({ text: '' }))
  return { runs, statusRuns, toasts, submitted, clock }
}

/** The drawn text, a line for each Text; a Text inside a Text is a run of its line. */
export function textOf(tree: unknown, inText = false): string {
  if (typeof tree === 'string' || typeof tree === 'number') return String(tree)
  if (Array.isArray(tree)) return tree.map(kid => textOf(kid, inText)).join('')
  if (typeof tree !== 'object' || !tree) return ''
  const props = Reflect.get(tree, 'props') as Record<string, unknown> | undefined
  const label = typeof props?.label === 'string' ? props.label : ''
  const kids = Reflect.get(tree, 'children') ?? props?.children ?? []
  const isText = Reflect.get(tree, 'type') === 'Text'
  return `${label}${textOf(kids, inText || isText)}${isText && !inText ? '\n' : ''}`
}

export const verbs = (runs: string[][]) => runs.map(argv => argv.slice(2).join(' '))

export type Posting = { post: (data: JsonValue, scope?: { in?: string }) => Promise<void> }

// Sequence numbers only ever grow, so each test's keys are new to its pane.
let lastSeq = 0

/** Posts keys as the client does, each with the next sequence number. */
export const press = (ui: Posting, ...keys: string[]) => ui.post({ type: 'keys', keys: keys.map(key => ({ seq: ++lastSeq, key })) }, { in: 'yard' })

/** The acknowledged sequence number the pane hands its client. */
export async function ackSeqOf(ui: { drawn: () => Promise<unknown> }): Promise<unknown> {
  const client = await ui.drawn()
  const props = Reflect.get(client as object, 'props') as { props?: { ackSeq?: unknown } } | undefined
  return props?.props?.ackSeq
}
