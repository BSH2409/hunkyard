import type { On } from 'claude-code'
import { describe, expect, mock, test } from 'claude-code/testing'

import { fenced, withoutPrompts } from '../hooks/copy-buttons'
import { columnsOf, joined } from '../hooks/line'

const OPTIONS = { options: { switchesFile: '/tools.json', signalDir: '/signals', hunkyardBin: '/bin/hunkyard' } }
const SESSION = { surface: 'terminal', isInteractive: true, cwd: '/work' } as const

function world(on: On, options: Record<string, string>, isOn = true) {
  const copied: string[] = []
  mock.clock(on)
  on('session.start', ($, e) => ({ cwd: e.cwd }))
  on('fs.read', ($, e) => {
    if (e.path !== '/tools.json') throw new Error('ENOENT')
    return { value: JSON.stringify({ format: 1, claude: { copy: isOn }, options }) }
  })
  on('env.set', () => ({ value: {} }))
  on('command.list', () => ({ value: [] }))
  on('command.register', ($, e) => ({ value: { command: e.name } }))
  on('process.run', () => ({ value: { exitCode: 0, stdout: '{}', stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }))
  on('ui.copy', ($, e) => {
    copied.push(e.text)
    return { value: { isCopied: true } }
  })
  on('ui.render', { component: 'CodeBlock' }, ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text>drawn</Text>
  })
  on('ui.render', { component: 'AssistantMessage' }, ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text>drawn</Text>
  })
  on('ui.render', { component: 'ToolUse' }, ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text>drawn</Text>
  })
  return copied
}

const SITE = { plugin: 'hunkyard-tools', surface: 'terminal', requestId: 'one' } as const

const block = (source: string, language = 'sh') => ({ ...SITE, component: 'CodeBlock', props: { language, source, isClosed: true } }) as const

const reply = (text: string, isSummary?: true) => ({ ...SITE, component: 'AssistantMessage', props: { text, isFirstOfReply: true, ...(isSummary && { isSummary }) } }) as const

const call = (tool: string, input: unknown, output?: unknown) =>
  ({ ...SITE, component: 'ToolUse', props: { tool_use_id: 'one', tool, input, output, isRunning: output === undefined, isErrored: typeof output === 'string', isInterrupted: false } }) as const

type Site = ReturnType<typeof block> | ReturnType<typeof reply> | ReturnType<typeof call>

const ALL = { 'copy.fenced': 'on', 'copy.replies': 'on', 'copy.commands': 'on', 'copy.output': 'on', 'copy.paths': 'on' }
const LONG = 'one\ntwo\nthree\nfour\nfive'

describe('the copy buttons', () => {
  const cases: [string, Record<string, string>, Site, Record<string, string>][] = [
    ['are only under code blocks at first', {}, call('Bash', { command: 'ls' }, { stdout: 'a', stderr: '' }), {}],
    ['leave replies alone at first', {}, reply(LONG), {}],
    ['copy a block twice', ALL, block('ls'), { copy: 'ls', 'copy-fenced': '```sh\nls\n```' }],
    ['leave out short blocks', { 'copy.block-lines': '2' }, block('ls'), {}],
    ['leave out blocks', { 'copy.blocks': 'off' }, block('ls'), {}],
    ['copy a session without its prompts', { 'copy.strip-prompts': 'on' }, block('$ ls\na\n$ pwd'), { copy: 'ls\npwd' }],
    ['keep a dollar in other languages', { 'copy.strip-prompts': 'on' }, block('$ x', 'php'), { copy: '$ x' }],
    ['copy a long reply', ALL, reply(LONG), { 'copy-reply': LONG }],
    ['leave out a short reply', ALL, reply('Done.'), {}],
    ['leave out a summary', ALL, reply(LONG, true), {}],
    ['copy a command and its output', ALL, call('Bash', { command: 'make' }, { stdout: 'built', stderr: 'slow' }), { 'copy-command': 'make', 'copy-output': 'built\nslow' }],
    ['copy why a command failed', ALL, call('Bash', { command: 'make' }, 'Exit code 2'), { 'copy-command': 'make', 'copy-output': 'Exit code 2' }],
    ['copy a running command', ALL, call('Bash', { command: 'make' }), { 'copy-command': 'make' }],
    ['copy the path of a file', ALL, call('Edit', { file_path: '/work/a.go' }, {}), { 'copy-path': '/work/a.go' }],
    ['have nothing to copy of another tool', ALL, call('Grep', { pattern: 'x' }, {}), {}],
  ]
  for (const [name, options, site, wanted] of cases) {
    test(name, OPTIONS, async ($, on) => {
      const copied = world(on, options)
      await $.session.start(SESSION)
      const ui = await $.ui.mount(site as ReturnType<typeof block>)
      expect((await ui.findAll({ type: 'Button' })).length).toBe(Object.keys(wanted).length)
      for (const key of Object.keys(wanted)) await ui.press({ key })
      expect(copied).toEqual(Object.values(wanted))
      await ui.unmount()
    })
  }

  test('are absent while the tool is off', OPTIONS, async ($, on) => {
    world(on, ALL, false)
    await $.session.start(SESSION)
    for (const site of [block('ls'), reply(LONG), call('Bash', { command: 'ls' }, { stdout: 'a' })]) {
      const ui = await $.ui.mount(site as ReturnType<typeof block>)
      expect((await ui.findAll({ type: 'Button' })).length).toBe(0)
    }
  })

  test('read as the user likes', OPTIONS, async ($, on) => {
    world(on, { ...ALL, 'copy.label': 'icon' })
    await $.session.start(SESSION)
    const ui = await $.ui.mount(block('ls'))
    expect((await ui.findAll({ type: 'Button' })).map(button => button.props.label)).toEqual(['⧉', '⧉ as Markdown'])
  })
})

describe('the text', () => {
  test('of a session keeps commands over several lines', () => {
    expect(withoutPrompts('$ docker run \\\n>   -it x\nhello\n$ ls')).toBe('docker run \\\n  -it x\nls')
    expect(withoutPrompts('ls\npwd')).toBe('ls\npwd')
  })

  test('in a fence can hold a fence', () => {
    expect(fenced('md', '```\nx\n```')).toBe('````md\n```\nx\n```\n````')
  })
})

describe('a text added to the status line', () => {
  test('takes its room from the gap before the right edge', () => {
    const line = `left${' '.repeat(10)}right`
    expect(joined(line, ' +more', 40)).toBe(`${line} +more`)
    expect(joined(line, ' +more', 19)).toBe(`left${' '.repeat(4)}right +more`)
    expect(columnsOf(joined(line, ' +more', 19))).toBe(19)
    expect(joined(line, ' +more', 12)).toBe(`${line} +more`)
    expect(joined('left  right', ' +more', 12)).toBe('left  right +more')
  })
})
