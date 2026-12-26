import type { JsonValue } from 'claude-code'
import { describe, expect, test } from 'claude-code/testing'

import { DONE, LISTED, MOUNT, PANE_PROPS, type Posting, type Reply, SESSION, TURN, ackSeqOf, press, textOf, verbs, world, yard } from './harness'

describe('/yard', () => {
  test('opens the pane on the suggestions after listing the inventory', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    expect(runs).toHaveLength(0)
    await $.command.run(yard())
    expect(runs).toEqual([['hunkyard', 'preferences', 'list', '--json']])

    const ui = await $.ui.mount(MOUNT)
    const drawn = textOf(await ui.drawn({ in: 'yard' }))
    expect(drawn).toContain('Suggestions')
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
    expect(drawn).not.toContain('Suggestions')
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
    expect(toasts).toEqual(['Asked Claude about this suggestion.'])
    expect(runs).toHaveLength(1)
  })

  test('P on the Rules tab asks Claude to polish the scope shown with the polish skill', async ($, on) => {
    const { runs, toasts, submitted } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, '2')
    await press(ui, 'o')
    await press(ui, 'P')
    expect(submitted).toHaveLength(1)
    expect(submitted[0]).toContain('hunkyard-preferences-polish skill')
    expect(submitted[0]).toContain('the global rules only')
    expect(submitted[0]).toContain('I will apply your recommendation in the Yard pane')
    expect(toasts).toEqual(['Asked Claude to polish these rules.'])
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
    expect(drawn).toContain('· "Le" ')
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
    await ui.press({ key: 'esc' })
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

describe('the pointer', () => {
  type Entry = { seq: number; key: string } | { seq: number; click: { x: number; y: number } }
  const post = (ui: Posting, entries: Entry[]) => ui.post({ type: 'keys', keys: entries }, { in: 'yard' })
  const WIDE = { ...MOUNT, props: { ...PANE_PROPS, bodyColumns: 100 } }
  const wheel = (row: number, by: number, pointer = true) =>
    ({
      component: 'Pane',
      requestId: 'hunkyard-yard',
      offset: 0,
      by,
      bodyRows: 30,
      contentRows: 30,
      origin: { kind: 'person' },
      ...(pointer ? { pointer: { column: 5, row } } : {}),
    }) as const

  test('a post mixing keys and clicks applies them in order, once', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    // The Rules tab draws the header, the global group's header, then rule_cand, rule_dup1, rule_dup2.
    const entries: Entry[] = [
      { seq: 1, key: '2' },
      { seq: 2, click: { x: 5, y: 4 } },
      { seq: 3, key: 'p' },
    ]
    await post(ui, entries)
    await post(ui, entries)
    expect(verbs(runs)).toEqual(['list --json', 'pin rule_dup2 --json', 'list --json'])
    expect(await ackSeqOf(ui)).toBe(3)
  })

  test('malformed click entries are dropped', async ($, on) => {
    const { runs } = world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    const before = textOf(await ui.drawn({ in: 'yard' }))
    for (const entry of [
      { seq: 1, click: { x: -1, y: 2 } },
      { seq: 1, click: { x: 1.5, y: 2 } },
      { seq: 1, click: { x: 5 } },
      { seq: 1, click: { x: '5', y: 2 } },
      { seq: 1, click: [5, 2] },
      { seq: 1, click: null },
      { seq: 1, key: '2', click: { x: 5, y: 2 } },
      { seq: 1, wheel: { x: 5, y: 2, delta: 1 } },
      { click: { x: 5, y: 2 } },
    ] as JsonValue[]) {
      await ui.post({ type: 'keys', keys: [entry] }, { in: 'yard' })
    }
    expect(textOf(await ui.drawn({ in: 'yard' }))).toBe(before)
    expect(await ackSeqOf(ui)).toBe(0)
    expect(runs).toHaveLength(1)
  })

  test('a click uses the size the pane was last drawn at', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await post(ui, [{ seq: 1, click: { x: 70, y: 2 } }])
    expect(textOf(await ui.drawn({ in: 'yard' }))).toMatch(/❯ {3}DUPLICATE/)

    await ui.redraw(WIDE.props)
    await post(ui, [{ seq: 2, click: { x: 70, y: 2 } }])
    expect(textOf(await ui.drawn({ in: 'yard' }))).toMatch(/❯ {3}STALE 31d/)
  })

  test('a press of the primary button in the client selects the row under it', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await ui.pointer({ type: 'down', x: 5, y: 2, button: 'right', in: 'yard' })
    await ui.pointer({ type: 'up', x: 5, y: 2, button: 'left', in: 'yard' })
    await ui.pointer({ type: 'move', x: 5, y: 2, in: 'yard' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).toMatch(/❯ {3}DUPLICATE/)
    await ui.pointer({ type: 'down', x: 5, y: 2, button: 'left', in: 'yard' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).toMatch(/❯ {3}STALE 31d/)
    expect(await ackSeqOf(ui)).toBe(1)
  })

  test('the wheel over the list moves the selection three rows', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await press(ui, '2')
    await $.ui.scroll(wheel(0, 1))
    expect(textOf(await ui.drawn({ in: 'yard' }))).toMatch(/❯ .*Name test helpers/)
    await $.ui.scroll(wheel(2, 1, false))
    expect(textOf(await ui.drawn({ in: 'yard' }))).toMatch(/❯ .*Name test helpers/)
    // Row 1 is the global group's header: the wheel over it moves the selection too.
    await $.ui.scroll(wheel(1, 1))
    expect(textOf(await ui.drawn({ in: 'yard' }))).toMatch(/❯ .*Leave test files/)
    await $.ui.scroll(wheel(2, -1))
    expect(textOf(await ui.drawn({ in: 'yard' }))).toMatch(/❯ .*Name test helpers/)
  })

  test('the close button shows with the menu open and closes it; a press on its row is no click', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    expect(await ui.find({ type: 'Button', in: 'yard' })).toBeUndefined()
    await ui.key({ key: 'return', in: 'yard' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).toContain('Keep separate')
    expect((await ui.find({ type: 'Button', in: 'yard' }))?.props.label).toBe('close')

    await ui.pointer({ type: 'down', x: 2, y: 29, button: 'left', in: 'yard' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).toContain('Keep separate')
    await ui.press({ key: 'esc' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).not.toContain('Keep separate')
    expect(await ui.find({ type: 'Button', in: 'yard' })).toBeUndefined()
  })

  test('the close button closes help', async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await ui.key({ key: '?', in: 'yard' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).toContain('closes help')
    await ui.press({ key: 'esc' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).not.toContain('closes help')
  })

  test("the host's left and right switch tabs", async ($, on) => {
    world(on)
    await $.session.start(SESSION)
    await $.command.run(yard())
    const ui = await $.ui.mount(MOUNT)
    await ui.key({ key: 'right', in: 'yard' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).toContain('[Rules 3]')
    await ui.key({ key: 'left', in: 'yard' })
    expect(textOf(await ui.drawn({ in: 'yard' }))).toContain('[Suggestions 2]')
  })
})
