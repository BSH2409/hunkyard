import type { On } from 'claude-code'
import { describe, expect, mock, test } from 'claude-code/testing'

const OPTIONS = { options: { switchesFile: '/tools.json', signalDir: '/signals', hunkyardBin: '/bin/hunkyard' } }
const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const
const COMMAND = "cd ~/'my work' && codex 'Continue from ~/.hunkyard/handoffs/my-work-1228-1a2b3c.md'"
const RUN = { command: 'hunkyard', args: 'handoff', origin: { kind: 'composer' }, presentation: { isFullscreen: true, columns: 160 } } as const
const PANE = {
  plugin: 'hunkyard-tools',
  surface: 'terminal',
  component: 'Pane',
  requestId: 'hunkyard-tools-handoff',
  viewport: { columns: 160, rows: 40 },
  props: { title: 'Handoff', isFocused: true, bodyColumns: 52, placement: 'dock', scroll: { offset: 0, bodyRows: 30 }, view: {} },
} as const

function world(on: On, isOn: boolean, refusal = '') {
  mock.clock(on)
  const runs: string[] = []
  const opened: string[] = []
  const copied: string[] = []
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('session.id', () => ({ value: 'session-1' }))
  on('fs.read', ($, e) => {
    if (e.path !== '/tools.json') throw new Error('ENOENT')
    return { value: JSON.stringify({ format: 1, claude: { handoff: isOn } }) }
  })
  on('env.set', () => ({ value: {} }))
  on('command.list', () => ({ value: [] }))
  on('command.register', ($, e) => ({ value: { command: e.name } }))
  on('process.run', ($, e) => {
    const verb = e.argv.slice(1).join(' ')
    runs.push(verb)
    const reply = verb.startsWith('handoff ') ? (refusal ? { error: refusal } : { to: 'codex', file: '/x.md', command: COMMAND }) : {}
    return { value: { exitCode: 'error' in reply ? 1 : 0, stdout: JSON.stringify(reply), stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }
  })
  on('ui.copy', ($, e) => {
    copied.push(e.text)
    return { value: { isCopied: true } }
  })
  on('ui.open', ($, e) => {
    opened.push(e.id)
    return { value: { isPlaced: true } }
  })
  return { runs, opened, copied }
}

describe('/hunkyard handoff', () => {
  test('hands off its own session and copies the command', OPTIONS, async ($, on) => {
    const { runs, opened, copied } = world(on, true)
    await $.session.start(SESSION)
    expect((await $.command.run(RUN)).text).toBe('Handoff to Codex is ready.')
    expect(runs).toContain('handoff session-1 --json')
    expect(opened).toEqual(['hunkyard-tools-handoff'])
    const ui = await $.ui.mount(PANE)
    const texts = async () => (await ui.findAll({ type: 'Text' })).map(({ text }) => text)
    expect(await texts()).toEqual(['Handoff to Codex is ready', COMMAND])
    await ui.press({ key: 'copy' })
    expect(copied).toEqual([COMMAND])
    expect(await texts()).toContain('copied')
  })

  test('says why there is none', OPTIONS, async ($, on) => {
    const { opened } = world(on, true, 'session session-1 has no request to hand off')
    await $.session.start(SESSION)
    expect((await $.command.run(RUN)).text).toBe('session session-1 has no request to hand off')
    expect(opened).toEqual([])
  })

  test('names the switch while it is off', OPTIONS, async ($, on) => {
    const { runs } = world(on, false)
    await $.session.start(SESSION)
    expect((await $.command.run(RUN)).text).toBe('Switch Handoff on in /hunkyard tools.')
    expect(runs.some(run => run.startsWith('handoff'))).toBe(false)
  })
})
