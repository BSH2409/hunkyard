import type { EngineInterface, On, RenderInput } from 'claude-code'

import { isRecord } from '../yard/hooks/json'
import { isOn, isOptionOn, optionNumber, optionText } from './switches'

const SHOWN_MS = 2000
const SHELLS = new Set(['', 'sh', 'bash', 'zsh', 'shell', 'console', 'shell-session', 'terminal'])
const PROMPT = /^\s*\$ /

type Site = RenderInput<'CodeBlock'> | RenderInput<'AssistantMessage'> | RenderInput<'ToolUse'> | RenderInput<'Pane'>

/** what names the button beside others, and is empty where there is one. */
type Copyable = { key: string; what: string; text: string }

const outcomes = new Map<string, { isCopied: boolean; text: string }>()

async function copy($: EngineInterface, id: string, press: { text: string; surface: string }) {
  const result = await $.ui.copy({ text: press.text, surface: press.surface as never })
  const outcome = result.isCopied ? { isCopied: true, text: 'copied' } : { isCopied: false, text: `not copied: ${result.reason}` }
  outcomes.set(id, outcome)
  $.ui.invalidate('ui.render')
  $.clock.after(SHOWN_MS, () => {
    if (outcomes.get(id) !== outcome) return
    outcomes.delete(id)
    $.ui.invalidate('ui.render')
  })
}

function labelOf(what: string) {
  const style = optionText('copy.label')
  const verb = style === 'icon' ? '⧉' : style === 'both' ? '⧉ copy' : 'copy'
  return what === '' ? verb : `${verb} ${what}`
}

/** What the last press did replaces the button for a moment. */
export function CopyButton($: EngineInterface, e: Site, source: string, key = 'copy', what = '') {
  const { Button, Text } = $.ui.resolve(e)
  const id = `${e.requestId} ${key}`
  const outcome = outcomes.get(id)
  if (outcome) return <Text color={outcome.isCopied ? 'success' : 'error'}>{outcome.text}</Text>
  return <Button key={key} variant="primary" label={labelOf(what)} onPress={press => copy($, id, { text: source, surface: press.surface })} />
}

/** Without the prompts of a shell session, and what its commands printed. */
export function withoutPrompts(source: string): string {
  const lines = source.split('\n')
  if (!lines.some(line => PROMPT.test(line))) return source
  const commands: string[] = []
  let continues = false
  for (const line of lines) {
    if (!continues && !PROMPT.test(line)) continue
    commands.push(line.replace(continues ? /^\s*> / : PROMPT, ''))
    continues = line.endsWith('\\')
  }
  return commands.join('\n')
}

/** With a fence longer than any in source. */
export function fenced(language: string, source: string): string {
  const longest = Math.max(2, ...(source.match(/`{3,}/g) ?? []).map(ticks => ticks.length))
  const fence = '`'.repeat(longest + 1)
  return `${fence}${language}\n${source}\n${fence}`
}

const lineCount = (text: string) => text.trim().split('\n').length

function copyablesOfBlock({ language, source, isClosed }: RenderInput<'CodeBlock'>['props']): Copyable[] {
  if (!isClosed || source === '' || lineCount(source) < optionNumber('copy.block-lines')) return []
  const isSession = isOptionOn('copy.strip-prompts') && SHELLS.has(language)
  return [
    ...(isOptionOn('copy.blocks') ? [{ key: 'copy', what: '', text: isSession ? withoutPrompts(source) : source }] : []),
    ...(isOptionOn('copy.fenced') ? [{ key: 'copy-fenced', what: 'as Markdown', text: fenced(language, source) }] : []),
  ]
}

function copyablesOfReply({ text, isSummary }: RenderInput<'AssistantMessage'>['props']): Copyable[] {
  // A summary is not what Claude wrote.
  if (!isOptionOn('copy.replies') || isSummary || text.trim() === '' || lineCount(text) < optionNumber('copy.reply-lines')) return []
  return [{ key: 'copy-reply', what: 'reply', text }]
}

/** A call that failed has the text the model read in place of the result. */
function printedBy(output: unknown): string {
  if (typeof output === 'string') return output
  if (!isRecord(output)) return ''
  return [output.stdout, output.stderr].filter(part => typeof part === 'string' && part !== '').join('\n')
}

function copyablesOfCall({ tool, input, output }: RenderInput<'ToolUse'>['props']): Copyable[] {
  if (!isRecord(input)) return []
  if (tool === 'Bash') {
    const printed = printedBy(output)
    return [
      ...(isOptionOn('copy.commands') && typeof input.command === 'string' ? [{ key: 'copy-command', what: 'command', text: input.command }] : []),
      ...(isOptionOn('copy.output') && printed !== '' ? [{ key: 'copy-output', what: 'output', text: printed }] : []),
    ]
  }
  const path = input.file_path ?? input.notebook_path
  return isOptionOn('copy.paths') && typeof path === 'string' ? [{ key: 'copy-path', what: 'path', text: path }] : []
}

function CopyRow($: EngineInterface, e: Site, copyables: Copyable[]) {
  const { Box } = $.ui.resolve(e)
  return (
    <Box flexDirection="row" gap={2}>
      {copyables.map(({ key, what, text }) => CopyButton($, e, text, key, what))}
    </Box>
  )
}

export function addCopyButtons(on: On) {
  on('ui.render', { component: 'CodeBlock' }, async ($, e, next) => {
    const drawn = await next(e)
    const copyables = isOn('copy') ? copyablesOfBlock(e.props) : []
    if (copyables.length === 0) return drawn
    const { Box } = $.ui.resolve(e)
    return (
      <Box flexDirection="column">
        {drawn}
        {CopyRow($, e, copyables)}
      </Box>
    )
  })
  on('ui.render', { component: 'AssistantMessage' }, async ($, e, next) => {
    const drawn = await next(e)
    const copyables = isOn('copy') ? copyablesOfReply(e.props) : []
    if (copyables.length === 0) return drawn
    const { Box } = $.ui.resolve(e)
    return (
      <Box flexDirection="column">
        {drawn}
        {CopyRow($, e, copyables)}
      </Box>
    )
  })
  on('ui.render', { component: 'ToolUse' }, async ($, e, next) => {
    const drawn = await next(e)
    const copyables = isOn('copy') ? copyablesOfCall(e.props) : []
    if (copyables.length === 0) return drawn
    const { Box } = $.ui.resolve(e)
    return (
      <Box flexDirection="column">
        {drawn}
        {CopyRow($, e, copyables)}
      </Box>
    )
  })
}
