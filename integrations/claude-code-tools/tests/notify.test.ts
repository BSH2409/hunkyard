import type { On } from 'claude-code'
import { describe, expect, mock, test } from 'claude-code/testing'

const OPTIONS = { options: { switchesFile: '/tools.json', signalDir: '/signals', hunkyardBin: '/bin/hunkyard' } }
const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const
const REQUEST = { model: 'claude-opus-5-6', promptModel: 'claude-opus-5-6', surfaces: ['terminal'], tools: ['Bash', 'Read'], outputStyle: null, traits: [] } as const

function world(on: On, switches: object) {
  mock.clock(on)
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('fs.read', ($, e) => {
    if (e.path !== '/tools.json') throw new Error('ENOENT')
    return { value: JSON.stringify({ format: 1, ...switches }) }
  })
  on('env.set', () => ({ value: {} }))
  on('command.list', () => ({ value: [] }))
  on('command.register', ($, e) => ({ value: { command: e.name } }))
  on('process.run', () => ({ value: { exitCode: 0, stdout: '{}', stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }))
  on('prompt.compose', () => ({ sections: [{ id: 'intro', text: 'You are Claude.', scope: 'shared' }] }))
}

const ON = { claude: { notify: true }, webhook: 'https://chat.example.com/?token=fixture' }

describe('the system prompt', () => {
  test('tells Claude how to reach the user, without the address', OPTIONS, async ($, on) => {
    world(on, ON)
    await $.session.start(SESSION)
    const { sections } = await $.prompt.compose(REQUEST)
    expect(sections.length).toBe(2)
    expect(sections[1]!.scope).toBe('session')
    expect(sections[1]!.text).toContain('hunkyard notify --kind')
    expect(sections[1]!.text).toContain('Only write when they seem to be away')
    expect(sections[1]!.text).not.toContain('fixture')
    expect(sections[1]!.text).toContain('in the last 3 minutes')
  })

  test('has the quiet time the user set', OPTIONS, async ($, on) => {
    world(on, { ...ON, options: { 'notify.quiet-minutes': '20' } })
    await $.session.start(SESSION)
    const { sections } = await $.prompt.compose(REQUEST)
    expect(sections[1]!.text).toContain('in the last 20 minutes')
    expect(sections[1]!.text).toContain('20 minutes have passed')
  })

  for (const [name, switches, tools] of [
    ['the tool is off', { ...ON, claude: {} }, ['Bash']],
    ['no webhook is set', { claude: ON.claude }, ['Bash']],
    ['the agent has no shell', ON, ['Read']],
  ] as const) {
    test(`is left alone when ${name}`, OPTIONS, async ($, on) => {
      world(on, switches)
      await $.session.start(SESSION)
      expect((await $.prompt.compose({ ...REQUEST, tools })).sections.length).toBe(1)
    })
  }
})

describe('the time the user was last active', () => {
  test('follows typing and prompts they send, at most every few seconds', OPTIONS, async ($, on) => {
    const clock = mock.clock(on)
    const set: string[] = []
    on('env.set', ($, e) => {
      if (e.name === 'HUNKYARD_USER_ACTIVE_AT') set.push(String(e.value))
      return { value: {} }
    })
    on('prompt.edit', ($, e) => ({ text: e.text, cursor: e.cursor }))
    on('prompt.submit', ($, e) => ({ text: e.text }))
    const typing = { text: '', cursor: 0, start: 0, end: 0, inputText: 'a' }
    await $.prompt.edit(typing)
    await $.prompt.edit(typing)
    expect(set.length).toBe(1)
    await clock.advance(60_000)
    await $.prompt.submit({ text: 'A task finished', origin: { kind: 'task-notification' } })
    expect(set.length).toBe(1)
    await $.prompt.submit({ text: 'Go on', origin: { kind: 'composer' } })
    expect(set.length).toBe(2)
    expect(Number(set[1]) - Number(set[0])).toBe(60_000)
  })
})
