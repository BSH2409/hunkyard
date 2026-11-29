import type { JsonValue, On, RenderPropsOf } from 'claude-code'
import { describe, expect, test } from 'claude-code/testing'

const PANE_PROPS: RenderPropsOf['Pane'] = {
  title: 'Yard',
  isFocused: true,
  bodyColumns: 48,
  placement: 'dock',
  scroll: { offset: 0, bodyRows: 30 },
  view: {},
}

const MOUNT = {
  plugin: 'hunkyard-yard',
  surface: 'terminal',
  component: 'Pane',
  requestId: 'hunkyard-yard',
  props: PANE_PROPS,
  viewport: { columns: 160, rows: 40 },
} as const

const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const

const TURN = { answer: '', durationMs: 1, isAborted: false, turnId: 't-1', reason: 'answer' } as const

const yard = (args = '') => ({ command: 'yard', args, origin: { kind: 'composer' }, presentation: { isFullscreen: true, columns: 160 } }) as const

const RULE = {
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

// The Rules tab lists rule_cand first; the inbox opens on the duplicate.
const INVENTORY = {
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

type Reply = { exitCode: number; stdout: string; stderr?: string }

const LISTED: Reply = { exitCode: 0, stdout: JSON.stringify(INVENTORY) }
const DONE: Reply = { exitCode: 0, stdout: JSON.stringify({ status: 'success', action: 'accepted', rule_id: 'rule_cand', generation_id: 'g-2' }) }

/** Stands for the engine: answers hunkyard runs with reply, or refuses to start them with 'missing'. */
function world(on: On, reply: (argv: readonly string[]) => Reply | 'missing' | Promise<Reply> = argv => (argv[2] === 'list' ? LISTED : DONE)) {
  const runs: string[][] = []
  const toasts: string[] = []
  const submitted: string[] = []
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('command.register', ($, e) => ({ value: { command: e.name } }))
  on('process.run', async ($, e) => {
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
  return { runs, toasts, submitted }
}

function textOf(tree: unknown): string {
  if (typeof tree === 'string' || typeof tree === 'number') return String(tree)
  if (Array.isArray(tree)) return tree.map(textOf).join('')
  if (typeof tree !== 'object' || !tree) return ''
  const props = Reflect.get(tree, 'props') as Record<string, unknown> | undefined
  const label = typeof props?.label === 'string' ? props.label : ''
  const kids = Reflect.get(tree, 'children') ?? props?.children ?? []
  return `${label}${textOf(kids)}${Reflect.get(tree, 'type') === 'Text' ? '\n' : ''}`
}

const verbs = (runs: string[][]) => runs.map(argv => argv.slice(2).join(' '))

type Posting = { post: (data: JsonValue, scope?: { in?: string }) => Promise<void> }

// Sequence numbers only ever grow, so each test's keys are new to its pane.
let lastSeq = 0

/** Posts keys as the client does, each with the next sequence number. */
const press = (ui: Posting, ...keys: string[]) => ui.post({ type: 'keys', keys: keys.map(key => ({ seq: ++lastSeq, key })) }, { in: 'yard' })

/** The acknowledged sequence number the pane hands its client. */
async function ackSeqOf(ui: { drawn: () => Promise<unknown> }): Promise<unknown> {
  const client = await ui.drawn()
  const props = Reflect.get(client as object, 'props') as { props?: { ackSeq?: unknown } } | undefined
  return props?.props?.ackSeq
}

describe('/yard', () => {
  test('opens the pane on the inbox after listing the inventory', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    expect(runs).toHaveLength(0)
    await $.command.run(yard())
    expect(runs).toEqual([['hunkyard', 'preferences', 'list', '--json']])

    const ui = await $.ui.mount(MOUNT)
    const drawn = textOf(await ui.drawn({ in: 'yard' }))
    expect(drawn).toContain('Inbox')
    expect(drawn).toContain('DUPLICATE')
  })

  test('the hunkyardBin option is the command it runs', { options: { hunkyardBin: '/opt/hk' } }, async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    expect(runs[0]?.[0]).toBe('/opt/hk')
  })

  test('a hunkyard that cannot start shows that the CLI is missing', async ($, on) => {
    world(on, () => 'missing')
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    const drawn = textOf(await ui.drawn({ in: 'yard' }))
    expect(drawn).toContain('hunkyard CLI not found')
    expect(drawn).not.toContain('Inbox')
  })

  test('a list the pane cannot read shows why, and r reloads', async ($, on) => {
    let isOld = true
    const usage: Reply = { exitCode: 2, stdout: '{"status":"usage","error_class":"LearnPreferences::CLIUsageError"}\n' }
    const { runs } = world(on, argv => (argv[2] === 'list' && isOld ? usage : LISTED))
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    const failed = textOf(await ui.drawn({ in: 'yard' }))
    expect(failed).toContain('hunkyard preferences list failed:')
    expect(failed).toContain('{"status":"usage"')
    expect(failed).toContain('r reload')

    isOld = false
    await press(ui, 'r')
    expect(verbs(runs)).toEqual(['list --json', 'list --json'])
    const drawn = textOf(await ui.drawn({ in: 'yard' }))
    expect(drawn).toContain('DUPLICATE')
    expect(drawn).not.toContain('failed')
  })

  test('/yard close closes the pane and turn.complete stops reloading', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.turn.complete(TURN)
    expect(runs).toHaveLength(0)

    await $.command.run(yard())
    await $.turn.complete(TURN)
    expect(verbs(runs)).toEqual(['list --json', 'list --json'])

    await $.command.run(yard('close'))
    await $.turn.complete(TURN)
    expect(runs).toHaveLength(2)
  })
})

describe('keys in the pane', () => {
  test('2 then a accepts the candidate and reloads', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, '2')
    await press(ui, 'a')
    expect(runs.slice(1)).toEqual([
      ['hunkyard', 'preferences', 'accept', 'rule_cand', '--json'],
      ['hunkyard', 'preferences', 'list', '--json'],
    ])
  })

  test('a refusal toasts its sentence and still reloads', async ($, on) => {
    const refusal = 'Rule rule_cand is no longer a candidate.'
    const rejected: Reply = { exitCode: 3, stdout: JSON.stringify({ status: 'rejected', error_code: 'not_candidate', error: refusal, rule_id: 'rule_cand' }) }
    const { runs, toasts } = world(on, argv => (argv[2] === 'list' ? LISTED : rejected))
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, '2')
    await press(ui, 'a')
    expect(toasts).toEqual([refusal])
    expect(verbs(runs).at(-1)).toBe('list --json')
  })

  test('a failure without a reply toasts the verb and the first line of stderr', async ($, on) => {
    const broken: Reply = { exitCode: 1, stdout: '', stderr: 'panic: store locked\ngoroutine 1' }
    const { toasts } = world(on, argv => (argv[2] === 'list' ? LISTED : broken))
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, '2')
    await press(ui, 'a')
    expect(toasts).toEqual(['hunkyard preferences accept failed: panic: store locked'])
  })

  test('A on a duplicate asks Claude about both rules', async ($, on) => {
    const { runs, toasts, submitted } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, 'A')
    expect(submitted).toHaveLength(1)
    expect(submitted[0]).toContain('rule_dup1')
    expect(submitted[0]).toContain('rule_dup2')
    expect(submitted[0]).toContain('I will apply your recommendation in the Yard pane')
    expect(toasts).toEqual(['Asked Claude about this inbox item.'])
    expect(runs).toHaveLength(1)
  })

  test('keys and reloads that arrive while a command runs wait for it, one process at a time', async ($, on) => {
    let release = () => {}
    const held = new Promise<void>(resolve => {
      release = resolve
    })
    let started = () => {}
    const isStarted = new Promise<void>(resolve => {
      started = resolve
    })
    let running = 0
    let mostRunning = 0
    const { runs } = world(on, async argv => {
      running += 1
      mostRunning = Math.max(mostRunning, running)
      if (argv[2] === 'accept' && runs.length === 2) {
        started()
        await held
      }
      for (let tick = 0; tick < 5; tick++) await Promise.resolve()
      running -= 1
      return argv[2] === 'list' ? LISTED : DONE
    })
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, '2')

    const first = press(ui, 'a')
    await isStarted
    const turn = $.turn.complete(TURN)
    const second = press(ui, 'a')
    for (let tick = 0; tick < 50; tick++) await Promise.resolve()
    expect(verbs(runs)).toEqual(['list --json', 'accept rule_cand --json'])

    release()
    await Promise.all([first, turn, second])
    expect(mostRunning).toBe(1)
    expect(verbs(runs).slice(0, 3)).toEqual(['list --json', 'accept rule_cand --json', 'list --json'])
    expect(verbs(runs).filter(verb => verb.startsWith('accept'))).toHaveLength(2)
    expect(verbs(runs).at(-1)).toBe('list --json')
  })

  test('an open form survives the reload at the end of a turn', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, '2')
    await press(ui, 'e')
    await $.turn.complete(TURN)
    expect(textOf(await ui.drawn({ in: 'yard' }))).toContain('Edit directive')
  })
})

describe('the keys message', () => {
  const WIDE = { ...MOUNT, props: { ...PANE_PROPS, bodyColumns: 100 } }
  const keys = (...entries: [number, string][]) => ({ type: 'keys', keys: entries.map(([seq, key]) => ({ seq, key })) })

  test('two entries in one post apply in order', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await ui.post(keys([1, '2'], [2, 'a']), { in: 'yard' })
    expect(verbs(runs)).toEqual(['list --json', 'accept rule_cand --json', 'list --json'])
  })

  test('the same post delivered twice applies once', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await ui.post(keys([1, '2'], [2, 'a']), { in: 'yard' })
    await ui.post(keys([1, '2'], [2, 'a']), { in: 'yard' })
    expect(verbs(runs)).toEqual(['list --json', 'accept rule_cand --json', 'list --json'])
  })

  test('a post that repeats an acknowledged entry applies only the new one', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(WIDE)
    await ui.post(keys([1, '2'], [2, '/'], [3, 'L']), { in: 'yard' })
    await ui.post(keys([3, 'L'], [4, 'e'], [5, 'enter']), { in: 'yard' })
    const drawn = textOf(await ui.drawn({ in: 'yard' }))
    expect(drawn).toContain('search: "Le"')
    expect(drawn).not.toContain('LLe')
  })

  test('the pane hands its client the highest sequence number received', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    expect(await ackSeqOf(ui)).toBe(0)
    await ui.post(keys([1, '2'], [2, 'j']), { in: 'yard' })
    expect(await ackSeqOf(ui)).toBe(2)

    // The client numbers its keys on from there and drops what was acknowledged.
    await ui.key({ key: 'j', in: 'yard' })
    expect(await ackSeqOf(ui)).toBe(3)
    expect(textOf(await ui.drawn({ in: 'yard' }))).toMatch(/❯ .*Leave test files/)
  })

  test('a malformed post changes nothing', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    const before = textOf(await ui.drawn({ in: 'yard' }))
    for (const data of [
      { type: 'key', key: '2' },
      { type: 'keys', keys: '2' },
      { type: 'keys', keys: [{ seq: '1', key: '2' }] },
      { type: 'keys', keys: [{ seq: 1.5, key: '2' }] },
      { type: 'keys', keys: [{ seq: 1, key: '' }] },
      { type: 'keys', keys: [{ seq: 1 }] },
      { type: 'keys', keys: [null, 7] },
      'keys',
      null,
    ] as JsonValue[]) {
      await ui.post(data, { in: 'yard' })
    }
    expect(textOf(await ui.drawn({ in: 'yard' }))).toBe(before)
    expect(await ackSeqOf(ui)).toBe(0)
    expect(runs).toHaveLength(1)
  })
})

describe('the client', () => {
  test('host key names reach the model as its key names', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await ui.resize({ columns: 48, rows: 30, in: 'yard' })

    await ui.key({ key: '2', in: 'yard' })
    await ui.key({ key: 'pagedown', in: 'yard' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).toMatch(/❯ .*Leave test files/)
    await ui.key({ key: 'home', in: 'yard' })
    await ui.key({ key: 'a', ctrl: true, in: 'yard' })
    expect(runs).toHaveLength(1)
    await ui.key({ key: 'e', in: 'yard' })
    await ui.key({ key: 'left', in: 'yard' })
    await ui.key({ key: 'delete', in: 'yard' })
    await ui.key({ key: 'return', in: 'yard' })
    expect(runs[1]).toEqual(['hunkyard', 'preferences', 'edit', 'rule_cand', '--directive', 'Name test helpers after what they check', '--json'])
  })

  test('a paste arrives as one key and fills the search', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await ui.key({ key: '2', in: 'yard' })
    await ui.key({ key: '/', in: 'yard' })
    await ui.key({ key: 'Leave test', in: 'yard' })
    await ui.key({ key: 'return', in: 'yard' })
    const drawn = textOf(await ui.drawn({ in: 'yard' }))
    expect(drawn).toContain('Leave test files')
    expect(drawn).not.toContain('Keep test files')
    expect(drawn).not.toContain('Name test helpers')
  })

  test('cancel leaves a form, since Escape never reaches the pane', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await ui.key({ key: '2', in: 'yard' })
    await ui.key({ key: 'g', in: 'yard' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).toContain('Rescope')
    await ui.press({ key: 'cancel' })
    const drawn = textOf(await ui.drawn({ in: 'yard' }))
    expect(drawn).not.toContain('Rescope')
    expect(drawn).not.toContain('cancel')
  })

  test('ctrl+g leaves a form from the keyboard', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await ui.key({ key: '2', in: 'yard' })
    await ui.key({ key: 'e', in: 'yard' })
    let drawn = textOf(await ui.drawn({ in: 'yard' }))
    expect(drawn).toContain('Edit directive')
    expect(drawn).toContain('ctrl+g cancel')
    expect(drawn).not.toContain('esc cancel')

    await ui.key({ key: 'g', ctrl: true, in: 'yard' })
    drawn = textOf(await ui.drawn({ in: 'yard' }))
    expect(drawn).not.toContain('Edit directive')
    expect(runs).toHaveLength(1)
  })
})
