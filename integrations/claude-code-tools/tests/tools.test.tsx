import type { On } from 'claude-code'
import { describe, expect, mock, test } from 'claude-code/testing'

const OPTIONS = { options: { switchesFile: '/tools.json', signalDir: '/signals', hunkyardBin: '/bin/hunkyard' } }
const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const
const PROMPT = { prompt: 'x', session_id: 's' }

type Row = { id: string; name: string; optional: boolean; claude: { state: string; detail?: string }; codex: { state: string; detail?: string } }

const NAMES: Record<string, string> = { copy: 'Copy button', yard: 'Yard sidebar', statusline: 'Status line' }

function world(on: On, initial: string[], replies: { update?: string; packs?: object[]; updateExit?: number; refuse?: string; skill?: string } = {}) {
  const switches = new Set(initial)
  const runs: string[] = []
  const commands = new Set<string>()
  const opened: string[] = []
  const copied: string[] = []
  const env: Record<string, string | undefined> = {}
  const state = { file: null as string | null, isCopied: true }
  const clock = mock.clock(on)
  const rows = (): Row[] =>
    Object.entries(NAMES).map(([id, name]) => ({
      id,
      name,
      optional: id === 'copy',
      claude: { state: id !== 'copy' ? 'always on' : switches.has(id) ? 'on' : 'off' },
      codex: id === 'copy' ? { state: 'built in', detail: '/copy' } : { state: 'not available' },
    }))
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('classic.UserPromptSubmit', () => ({}))
  on('fs.read', ($, e) => {
    if (e.path !== '/tools.json') throw new Error('ENOENT')
    return { value: state.file ?? JSON.stringify({ format: 1, claude: Object.fromEntries([...switches].map(id => [id, true])) }) }
  })
  on('env.set', ($, e) => {
    env[e.name] = e.value
    return { value: {} }
  })
  on('command.list', () => ({ value: replies.skill ? [{ name: replies.skill, description: '', source: 'user' }] : [] }))
  on('command.run', ($, e) => ({ text: `skill got ${e.args}` }))
  on('command.register', ($, e) => {
    commands.add(e.name)
    return { value: { command: e.name } }
  })
  on('process.run', ($, e) => {
    const verb = e.argv.slice(1).join(' ')
    runs.push(verb)
    const reply = (stdout: string, exitCode = 0, stderr = '') => ({ value: { exitCode, stdout, stderr, isStdoutTruncated: false, isStderrTruncated: false } })
    if (verb === '_update-check --daily') return reply(JSON.stringify({ available: replies.update ?? '', packs: replies.packs ?? [] }))
    if (verb.startsWith('preferences pack update ')) return reply('{}')
    if (verb === 'update --yes') return reply('', replies.updateExit ?? 0, replies.updateExit ? 'checksum mismatch\nmore' : '')
    const change = /^tools (on|off) (\w+) --json$/.exec(verb)
    if (change && replies.refuse) return reply('', 1, replies.refuse)
    if (change) change[1] === 'on' ? switches.add(change[2]!) : switches.delete(change[2]!)
    if (verb.startsWith('tools ')) return reply(JSON.stringify({ tools: rows() }))
    return reply('{}')
  })
  on('ui.copy', ($, e) => {
    copied.push(e.text)
    return { value: state.isCopied ? { isCopied: true } : { isCopied: false, reason: 'no-clipboard' } }
  })
  on('ui.open', ($, e) => {
    opened.push(e.id)
    return { value: { isPlaced: true } }
  })
  on('ui.render', { component: 'CodeBlock' }, ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text>{e.props.source}</Text>
  })
  return { switches, runs, opened, commands, copied, env, state, clock }
}

const block = (source: string, isClosed = true) =>
  ({ plugin: 'hunkyard-tools', surface: 'terminal', component: 'CodeBlock', requestId: `block-${source}`, props: { language: 'sh', source, isClosed } }) as const

const PANE = {
  plugin: 'hunkyard-tools',
  surface: 'terminal',
  component: 'Pane',
  requestId: 'hunkyard-tools-dashboard',
  viewport: { columns: 160, rows: 40 },
  props: { title: 'Hunkyard tools', isFocused: true, bodyColumns: 52, placement: 'dock', scroll: { offset: 0, bodyRows: 30 }, view: {} },
} as const

const BAND = {
  plugin: 'hunkyard-tools',
  surface: 'terminal',
  component: 'AbovePrompt',
  viewport: { columns: 160, rows: 40 },
  props: { hasSurvey: false, bodyColumns: 160 },
} as const

const openTools = { command: 'hunkyard', args: 'tools', origin: { kind: 'composer' }, presentation: { isFullscreen: true, columns: 160 } } as const

const words = async (ui: { findAll: (query: { type: 'Text' }) => Promise<{ text: string }[]> }) => (await ui.findAll({ type: 'Text' })).map(one => one.text).join('\n')

describe('the copy button', () => {
  test('copies the exact source and says so for two seconds', OPTIONS, async ($, on) => {
    const { copied, clock } = world(on, ['copy'])
    await $.session.start(SESSION)
    const ui = await $.ui.mount(block('git fetch\n  git rebase origin/main'))
    await ui.press({ key: 'copy' })
    expect(copied).toEqual(['git fetch\n  git rebase origin/main'])
    expect(await words(ui)).toContain('copied')
    await clock.advance(2_000)
    await ui.redraw()
    expect(await words(ui)).not.toContain('copied')
    expect((await ui.findAll({ type: 'Button' })).length).toBe(1)
  })

  test('says why nothing was copied', OPTIONS, async ($, on) => {
    const { state } = world(on, ['copy'])
    state.isCopied = false
    await $.session.start(SESSION)
    const ui = await $.ui.mount(block('ls'))
    await ui.press({ key: 'copy' })
    expect(await words(ui)).toContain('not copied: no-clipboard')
  })

  test('is absent while a block streams, when it is empty and when the tool is off', OPTIONS, async ($, on) => {
    const { switches } = world(on, ['copy'])
    await $.session.start(SESSION)
    for (const one of [block('ls', false), block('')]) {
      expect((await (await $.ui.mount(one)).findAll({ type: 'Button' })).length).toBe(0)
    }
    const ui = await $.ui.mount(block('pwd'))
    expect((await ui.findAll({ type: 'Button' })).length).toBe(1)
    switches.delete('copy')
    await $.classic.UserPromptSubmit(PROMPT)
    await ui.redraw()
    expect((await ui.findAll({ type: 'Button' })).length).toBe(0)
  })
})

describe('the switches', () => {
  test('leave copy off when the file is damaged or from a newer Hunkyard', OPTIONS, async ($, on) => {
    const { state } = world(on, [])
    for (const file of ['{', 'null', '{"format":2,"claude":{"copy":true}}', '{"format":1}']) {
      state.file = file
      await $.session.start(SESSION)
      expect((await (await $.ui.mount(block(`ls ${file}`))).findAll({ type: 'Button' })).length).toBe(0)
    }
  })

  test('do not hold the status line, whose animation is always on', OPTIONS, async ($, on) => {
    const { env } = world(on, [])
    await $.session.start(SESSION)
    expect(env.HUNKYARD_STATUSLINE_ANIMATED).toBe('1')
  })
})

describe('/hunkyard tools', () => {
  for (const skill of ['hunkyard', 'hunkyard:hunkyard']) {
    test(`leaves every other /${skill} to the skill`, OPTIONS, async ($, on) => {
      const { commands, runs } = world(on, [], { skill })
      await $.session.start(SESSION)
      expect(commands.has('hunkyard')).toBe(false)
      expect((await $.command.run({ ...openTools, command: skill, args: 'tools.md' })).text).toBe('skill got tools.md')
      expect(runs).not.toContain('tools --json')
      await $.command.run({ ...openTools, command: skill, args: ' tools ' })
      expect(runs).toContain('tools --json')
    })
  }

  test('has /hunkyard yard beside it, which opens the Yard', OPTIONS, async ($, on) => {
    const { opened, commands } = world(on, [], { skill: 'hunkyard' })
    await $.session.start(SESSION)
    expect(commands.has('yard')).toBe(true)
    expect((await $.command.run({ ...openTools, args: 'yard' })).text).toContain('Yard pane open')
    expect(opened).toEqual(['hunkyard-tools'])
    expect((await $.command.run(openTools)).text).toBe('Hunkyard tools open.')
  })

  test('exists without the skill, and says what it takes', OPTIONS, async ($, on) => {
    const { commands } = world(on, [])
    await $.session.start(SESSION)
    expect(commands.has('hunkyard')).toBe(true)
    expect((await $.command.run({ ...openTools, args: 'x' })).text).toContain('/hunkyard tools')
  })

  test('lists the tools and switches one', OPTIONS, async ($, on) => {
    const { runs } = world(on, ['copy'])
    await $.session.start(SESSION)
    await $.command.run(openTools)
    const ui = await $.ui.mount(PANE)
    expect(await words(ui)).toContain('Yard sidebar')
    expect(await words(ui)).toContain('/copy')
    expect(await words(ui)).toContain('always on')
    expect(await ui.find({ type: 'Button', key: 'yard' })).toBe(undefined)
    await ui.press({ key: 'copy' })
    expect(runs).toContain('tools off copy --json')
    expect((await ui.find({ type: 'Button', key: 'copy' }))?.text).toContain('off')
  })

  test('tests the clipboard when copy is switched on, and names the settings', OPTIONS, async ($, on) => {
    const { copied } = world(on, [])
    await $.session.start(SESSION)
    await $.command.run(openTools)
    const ui = await $.ui.mount(PANE)
    await ui.press({ key: 'copy' })
    expect(copied).toEqual(['Hunkyard copy works'])
    await ui.press({ key: 'not-pasted' })
    expect(await words(ui)).toContain('Applications in terminal may access clipboard')
    expect(await words(ui)).toContain('set-clipboard')
    await ui.press({ key: 'test-copy' })
    await ui.press({ key: 'pasted' })
    expect(await words(ui)).not.toContain('set-clipboard')
  })

  test('shows why a switch failed', OPTIONS, async ($, on) => {
    world(on, [], { refuse: 'claude plugin install failed\nlong output' })
    await $.session.start(SESSION)
    await $.command.run(openTools)
    const ui = await $.ui.mount(PANE)
    await ui.press({ key: 'copy' })
    expect(await words(ui)).toContain('claude plugin install failed')
    expect((await ui.find({ type: 'Button', key: 'copy' }))?.text).toContain('off')
  })
})

const STATUS = {
  plugin: 'hunkyard-tools',
  surface: 'terminal',
  component: 'StatusLine',
  viewport: { columns: 160, rows: 40 },
  props: { text: 'main', isManaged: false, isWorking: false, maxRows: 5, columns: 160 },
} as const

describe('updates', () => {
  const PACKS = [
    { pack: 'shared-go', added: 2, changed: 1, removed: 0 },
    { pack: 'shared-ruby', added: 1, changed: 0, removed: 0 },
  ]

  function statusLine(on: On) {
    const drawn = { text: null as string | null }
    on('ui.render', { component: 'StatusLine' }, ($, e, next) => {
      drawn.text = e.props.text
      return next(e)
    })
    return drawn
  }

  test('are named in the status line and never above the prompt', OPTIONS, async ($, on) => {
    world(on, [], { update: 'v9.0.0', packs: PACKS })
    const line = statusLine(on)
    await $.session.start(SESSION)
    await $.ui.mount(STATUS)
    expect(line.text).toContain('main · ')
    expect(line.text).toContain('Hunkyard v9.0.0 is available · 2 rule packs to update · /hunkyard tools')
    expect((await (await $.ui.mount(BAND)).findAll({ type: 'Button' })).length).toBe(0)
  })

  test('install from /hunkyard tools without questions', OPTIONS, async ($, on) => {
    const { runs } = world(on, [], { update: 'v9.0.0', packs: PACKS })
    const line = statusLine(on)
    await $.session.start(SESSION)
    await $.command.run(openTools)
    const ui = await $.ui.mount(PANE)
    expect(await words(ui)).toContain('2 rule packs to update: rules 3 added, 1 changed')
    await ui.press({ key: 'install-update' })
    expect(runs).toContain('update --yes')
    expect(await words(ui)).toContain('Updated to v9.0.0')
    await ui.press({ key: 'install-packs' })
    expect(runs).toContain('preferences pack update --yes --json shared-go shared-ruby')
    expect(await words(ui)).toContain('Updated 2 rule packs')
    await $.ui.mount(STATUS)
    expect(line.text).toBe('main')
  })

  test('say why one failed and can try again', OPTIONS, async ($, on) => {
    world(on, [], { update: 'v9.0.0', updateExit: 1 })
    await $.session.start(SESSION)
    await $.command.run(openTools)
    const ui = await $.ui.mount(PANE)
    await ui.press({ key: 'install-update' })
    expect(await words(ui)).toContain('Update failed: checksum mismatch')
    expect((await ui.find({ type: 'Button', key: 'install-update' }))?.text).toContain('try again')
  })

  test('say nothing when current', OPTIONS, async ($, on) => {
    const { runs } = world(on, [])
    const line = statusLine(on)
    await $.session.start(SESSION)
    await $.classic.UserPromptSubmit(PROMPT)
    expect(runs.filter(run => run.startsWith('_update-check'))).toEqual(['_update-check --daily'])
    await $.ui.mount(STATUS)
    expect(line.text).toBe('main')
  })
})
