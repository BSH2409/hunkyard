import type { On } from 'claude-code'
import { describe, expect, mock, test } from 'claude-code/testing'

const OPTIONS = { options: { switchesFile: '/tools.json', signalDir: '/signals', hunkyardBin: '/bin/hunkyard' } }
const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const
const STOP = { session_id: 's', cwd: '/work', stop_hook_active: false }

function world(on: On, reply: object, { isOn = true, runsForMs = 0 } = {}) {
  const clock = mock.clock(on)
  const stops: { argv: readonly string[]; stdin: unknown }[] = []
  const statuses: (string | undefined)[] = []
  const toasts: (string | undefined)[] = []
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('classic.Stop', () => ({}))
  on('classic.SubagentStop', () => ({}))
  on('fs.read', ($, e) => {
    if (e.path !== '/tools.json') throw new Error('ENOENT')
    return { value: JSON.stringify({ format: 1, claude: { tests: isOn }, tests: { 'work-1': 'make test' } }) }
  })
  on('env.set', () => ({ value: {} }))
  on('command.list', () => ({ value: [] }))
  on('command.register', ($, e) => ({ value: { command: e.name } }))
  on('process.run', async ($, e) => {
    let stdout = '{}'
    if (e.argv.includes('Stop')) {
      stops.push({ argv: e.argv.slice(1), stdin: JSON.parse(String(e.init?.stdin)) })
      if (runsForMs > 0) await clock.advance(runsForMs)
      stdout = JSON.stringify(reply)
    }
    return { value: { exitCode: 0, stdout, stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }
  })
  on('ui.status', ($, e) => {
    statuses.push(e.text)
    return { value: undefined }
  })
  on('ui.toast', ($, e) => {
    toasts.push(e.text)
    return { value: undefined }
  })
  return { stops, statuses, toasts }
}

describe('tests after edits', () => {
  test('sends a failure back and tells the user', OPTIONS, async ($, on) => {
    const { stops, statuses, toasts } = world(on, { continue: 'line 80\nbroken', notice: 'Tests after edits: failed, sent back to Claude Code' })
    await $.session.start(SESSION)
    expect((await $.classic.Stop(STOP)).block).toBe('line 80\nbroken')
    expect(toasts).toEqual(['Tests after edits: failed, sent back to Claude Code'])
    expect(stops).toEqual([{ argv: ['_tools-hook', '--host', 'claude', '--event', 'Stop'], stdin: STOP }])
    expect(statuses).toEqual([])
  })

  test('shows that tests run, and lets the turn end when they pass', OPTIONS, async ($, on) => {
    const { statuses } = world(on, { notice: 'Tests after edits: passed in 8s' }, { runsForMs: 8_000 })
    await $.session.start(SESSION)
    expect((await $.classic.Stop(STOP)).block).toBe(undefined)
    expect(statuses).toEqual(['running tests…', undefined])
  })

  test('runs nothing when it is off', OPTIONS, async ($, on) => {
    const { stops, statuses } = world(on, {}, { isOn: false })
    await $.session.start(SESSION)
    await $.classic.Stop(STOP)
    expect(stops).toEqual([])
    expect(statuses).toEqual([])
  })

  test('leaves subagents alone', OPTIONS, async ($, on) => {
    const { stops } = world(on, { notice: 'x' })
    await $.session.start(SESSION)
    await $.classic.SubagentStop({ stop_hook_active: false, agent_id: 'a1', agent_type: 'general-purpose', agent_transcript_path: '/a1.jsonl' })
    expect(stops).toEqual([])
  })
})
