import { describe, expect, mock, test } from 'claude-code/testing'

const OPTIONS = { options: { switchesFile: '/tools.json', signalDir: '/signals', hunkyardBin: '/bin/hunkyard' } }
const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const
const TRUST = 'Open /hooks in Codex'

const PANE = {
  plugin: 'hunkyard-tools',
  surface: 'terminal',
  component: 'Pane',
  requestId: 'hunkyard-tools-dashboard',
  viewport: { columns: 160, rows: 40 },
  props: { title: 'Hunkyard tools', isFocused: true, bodyColumns: 60, placement: 'dock', scroll: { offset: 0, bodyRows: 30 }, view: {} },
} as const

const openTools = { command: 'hunkyard', args: 'tools', origin: { kind: 'composer' }, presentation: { isFullscreen: true, columns: 160 } } as const

describe('the Codex column', () => {
  test('switches a tool there and says once what Codex waits for', OPTIONS, async ($, on) => {
    mock.clock(on)
    const runs: string[] = []
    const onInCodex = new Set(['secret-guard'])
    const row = (id: string, name: string) => ({
      id,
      name,
      optional: true,
      optional_in_codex: true,
      claude: { state: 'off' },
      codex: onInCodex.has(id) ? { state: 'needs approval', detail: TRUST } : { state: 'off' },
    })
    on('session.start', ($, e) => ({ cwd: e.cwd }))
    on('fs.read', () => ({ value: '{"format":1}' }))
    on('env.set', () => ({ value: {} }))
    on('command.list', () => ({ value: [] }))
    on('command.register', ($, e) => ({ value: { command: e.name } }))
    on('ui.open', () => ({ value: { isPlaced: true } }))
    on('process.run', ($, e) => {
      const verb = e.argv.slice(1).join(' ')
      runs.push(verb)
      const change = /^tools (on|off) (\S+) --host codex --json$/.exec(verb)
      if (change) change[1] === 'on' ? onInCodex.add(change[2]!) : onInCodex.delete(change[2]!)
      const tools = [
        { id: 'copy', name: 'Copy button', optional: true, optional_in_codex: false, claude: { state: 'off' }, codex: { state: 'built in', detail: '/copy' } },
        row('undo', 'Undo for commands'),
        row('secret-guard', 'Secret guard'),
      ]
      return { value: { exitCode: 0, stdout: JSON.stringify({ tools }), stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }
    })
    await $.session.start(SESSION)
    await $.command.run(openTools)
    const ui = await $.ui.mount(PANE)
    expect(await ui.find({ type: 'Button', key: 'copy-codex' })).toBe(undefined)
    await ui.press({ key: 'undo-codex' })
    expect(runs).toContain('tools on undo --host codex --json')
    expect((await ui.find({ type: 'Button', key: 'undo-codex' }))?.text).toContain('needs approval')
    expect((await ui.find({ type: 'Button', key: 'undo' }))?.text).toContain('off')
    const texts = (await ui.findAll({ type: 'Text' })).map(({ text }) => text)
    expect(texts.filter(text => text === TRUST).length).toBe(1)
    await ui.press({ key: 'undo-codex' })
    expect(runs).toContain('tools off undo --host codex --json')
  })
})
