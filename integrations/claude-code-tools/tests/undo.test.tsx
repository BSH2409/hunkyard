import type { On } from 'claude-code'
import { describe, expect, mock, test } from 'claude-code/testing'

const OPTIONS = { options: { switchesFile: '/tools.json', signalDir: '/signals', hunkyardBin: '/bin/hunkyard' } }
const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const

type Answer = { exitCode: number; reply: object }

function world(on: On, answer: Answer, isOn = true) {
  const runs: { verb: string; input: Record<string, unknown> }[] = []
  mock.clock(on)
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('session.id', () => ({ value: 'session-1' }))
  on('session.cwd', () => ({ value: '/work' }))
  on('fs.read', () => ({ value: JSON.stringify({ format: 1, claude: { undo: isOn } }) }))
  on('env.set', () => ({ value: {} }))
  on('command.list', () => ({ value: [] }))
  on('command.register', ($, e) => ({ value: { command: e.name } }))
  on('tool.call', () => ({ result: {} }))
  on('process.run', ($, e) => {
    const verb = e.argv.slice(1).join(' ')
    runs.push({ verb, input: e.init?.stdin ? JSON.parse(e.init.stdin) : {} })
    const result = (stdout: object, exitCode = 0) => ({ value: { exitCode, stdout: JSON.stringify(stdout), stderr: '', isStdoutTruncated: false, isStderrTruncated: false } })
    if (verb.endsWith('--event PostToolUse')) return result({ undo: { id: '3f2a91bc', files: 3 } })
    if (verb.startsWith('undo ')) return result(answer.reply, answer.exitCode)
    return result({})
  })
  on('ui.render', { component: 'ToolUse' }, ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text>the call</Text>
  })
  return { runs }
}

const row = (id: string) =>
  ({
    plugin: 'hunkyard-tools',
    surface: 'terminal',
    component: 'ToolUse',
    requestId: id,
    props: { tool_use_id: id, tool: 'Bash', input: { command: 'rm a' } },
  }) as never

const words = async (ui: { findAll: (query: { type: 'Text' }) => Promise<{ text: string }[]> }) => (await ui.findAll({ type: 'Text' })).map(one => one.text).join('\n')

describe('undo', () => {
  test('asks once, restores and says so', OPTIONS, async ($, on) => {
    const { runs } = world(on, { exitCode: 0, reply: { restored: 3, undo: 'aaaaaaaa' } })
    await $.session.start(SESSION)
    await $.tool.call({ tool: 'Bash', command: 'rm a', tool_use_id: 'call-1' } as never)
    const before = runs.find(({ verb }) => verb === '_tools-hook --host claude --event PreToolUse')
    expect(before?.input).toEqual({ session_id: 'session-1', cwd: '/work', tool_name: 'Bash', tool_use_id: 'call-1', tool_input: { command: 'rm a' } })
    const ui = await $.ui.mount(row('call-1'))
    expect(await words(ui)).toContain('3 files changed')
    await ui.press({ key: 'undo' })
    expect(await words(ui)).toContain('Restore 3 files?')
    await ui.press({ key: 'keep' })
    expect(await words(ui)).toContain('3 files changed')
    expect(runs.some(({ verb }) => verb.startsWith('undo '))).toBe(false)
    await ui.press({ key: 'undo' })
    await ui.press({ key: 'restore' })
    expect(runs.filter(({ verb }) => verb === 'undo 3f2a91bc --yes --json').length).toBe(1)
    expect(await words(ui)).toContain('3 files restored')
    expect((await ui.findAll({ type: 'Button' })).length).toBe(0)
  })

  for (const { name, changed, text } of [
    { name: 'the file that changed since', changed: ['main.go'], text: 'Not restored: main.go changed since' },
    { name: 'a few of many files that changed since', changed: ['a', 'b', 'c', 'd', 'e'], text: 'Not restored: a, b, c and 2 more changed since' },
  ]) {
    test(`names ${name}`, OPTIONS, async ($, on) => {
      world(on, { exitCode: 1, reply: { restored: 0, error: `${changed.join(', ')} changed since`, changed_since: changed } })
      await $.session.start(SESSION)
      await $.tool.call({ tool: 'Bash', command: 'rm a', tool_use_id: 'call-1' } as never)
      const ui = await $.ui.mount(row('call-1'))
      await ui.press({ key: 'undo' })
      await ui.press({ key: 'restore' })
      expect(await words(ui)).toContain(text)
    })
  }

  test('draws nothing for a call that changed nothing, or when it is off', OPTIONS, async ($, on) => {
    const { runs } = world(on, { exitCode: 0, reply: {} }, false)
    await $.session.start(SESSION)
    await $.tool.call({ tool: 'Bash', command: 'rm a', tool_use_id: 'call-1' } as never)
    expect(runs.some(({ verb }) => verb.startsWith('_tools-hook'))).toBe(false)
    expect((await (await $.ui.mount(row('call-1'))).findAll({ type: 'Button' })).length).toBe(0)
  })
})
