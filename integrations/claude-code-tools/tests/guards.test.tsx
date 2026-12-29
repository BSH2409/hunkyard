import type { On } from 'claude-code'
import { describe, expect, mock, test } from 'claude-code/testing'

const OPTIONS = { options: { switchesFile: '/tools.json', signalDir: '/signals', hunkyardBin: '/bin/hunkyard' } }
const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const
const REASON = 'discards uncommitted changes in 4 files'

function world(on: On, denied: object | null) {
  const state = { denied, runs: [] as string[], prompts: [] as string[], calls: [] as string[], refusal: '' }
  mock.clock(on)
  on('session.id', () => ({ value: 's' }))
  on('session.cwd', () => ({ value: '/work' }))
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('fs.read', () => ({ value: JSON.stringify({ format: 1, claude: { 'command-guard': true } }) }))
  on('env.set', () => ({ value: {} }))
  on('command.list', () => ({ value: [] }))
  on('command.register', ($, e) => ({ value: { command: e.name } }))
  on('process.run', ($, e) => {
    const verb = e.argv.slice(1).join(' ')
    state.runs.push(verb)
    const isRefused = verb.startsWith('tools allow') && state.refusal !== ''
    const stdout = verb.startsWith('_tools-hook') && verb.endsWith('PreToolUse') && state.denied ? JSON.stringify({ denied: state.denied }) : '{}'
    return { value: { exitCode: isRefused ? 1 : 0, stdout: isRefused ? '' : stdout, stderr: isRefused ? state.refusal : '', isStdoutTruncated: false, isStderrTruncated: false } }
  })
  on('tool.call', ($, e) => {
    state.calls.push(e.tool)
    return { result: { stdout: 'done', stderr: '', interrupted: false } } as never
  })
  on('prompt.submit', ($, e) => {
    state.prompts.push(e.text)
    return { text: e.text }
  })
  on('ui.render', { component: 'ToolUse' }, ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text>the call</Text>
  })
  return state
}

const row = (tool_use_id: string) =>
  ({ plugin: 'hunkyard-tools', surface: 'terminal', component: 'ToolUse', requestId: `row-${tool_use_id}`, props: { tool_use_id, tool: 'Bash', input: { command: 'git reset --hard' } } }) as never

const words = async (ui: { findAll: (query: { type: 'Text' }) => Promise<{ text: string }[]> }) => (await ui.findAll({ type: 'Text' })).map(one => one.text).join('\n')

const reset = (tool_use_id: string) => ({ tool: 'Bash', command: 'git reset --hard', tool_use_id }) as never

describe('a call a guard blocked', () => {
  test('does not run, and one press allows it and asks the agent to repeat it', OPTIONS, async ($, on) => {
    const state = world(on, { id: 'abc', reason: REASON })
    await $.session.start(SESSION)
    const { deny } = (await $.tool.call(reset('one'))) as { deny: string }
    expect(deny).toContain(REASON)
    expect(deny).toContain('! hunkyard tools allow abc')
    expect(state.calls).toEqual([])
    const ui = await $.ui.mount(row('one'))
    await ui.press({ key: 'allow-once' })
    expect(state.runs).toContain('tools allow abc')
    expect(await words(ui)).toContain('allowed once')
    expect((await ui.findAll({ type: 'Button' })).length).toBe(0)
    expect(state.prompts.length).toBe(1)
    state.denied = null
    await $.tool.call(reset('two'))
    expect(state.calls).toEqual(['Bash'])
  })

  test('says why it could not be allowed, and can try again', OPTIONS, async ($, on) => {
    const state = world(on, { id: 'old', reason: REASON })
    state.refusal = 'no blocked call has the ID old'
    await $.session.start(SESSION)
    await $.tool.call(reset('three'))
    const ui = await $.ui.mount(row('three'))
    await ui.press({ key: 'allow-once' })
    expect(await words(ui)).toContain('no blocked call has the ID old')
    expect((await ui.findAll({ type: 'Button' })).length).toBe(1)
    expect(state.prompts).toEqual([])
  })

  test('is never folded into a group, which would hide the button', OPTIONS, async ($, on) => {
    world(on, { id: 'abc', reason: REASON })
    const drawn: Record<string, boolean> = {}
    on('ui.render', { component: 'ToolGroup' }, ($, e) => {
      const { Text } = $.ui.resolve(e)
      drawn[e.requestId] = e.props.isExpanded
      return <Text>the group</Text>
    })
    await $.session.start(SESSION)
    await $.tool.call(reset('five'))
    for (const id of ['five', 'another']) {
      const calls = [{ tool_use_id: id, tool: 'Bash', input: {}, isRunning: false, isErrored: false, isInterrupted: false }]
      await $.ui.mount({ plugin: 'hunkyard-tools', surface: 'terminal', component: 'ToolGroup', requestId: id, props: { calls, isActive: false, isExpanded: false } } as never)
    }
    expect(drawn).toEqual({ five: true, another: false })
  })

  test('has no button when only the user may run it', OPTIONS, async ($, on) => {
    world(on, { reason: 'only the user can do this' })
    await $.session.start(SESSION)
    const { deny } = (await $.tool.call(reset('four'))) as { deny: string }
    expect(deny).not.toContain('tools allow')
    const ui = await $.ui.mount(row('four'))
    expect((await ui.findAll({ type: 'Button' })).length).toBe(0)
  })
})
