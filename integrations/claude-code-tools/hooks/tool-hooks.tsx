import type { EngineInterface, On, ToolCallInput } from 'claude-code'

import { DeniedRow, allowAndAskToRepeat, grantCall } from './denied-row'
import { ALLOW, KEEP, askToAllow } from './guard-question'
import { isRecord, runHunkyard } from './hunkyard'
import { type ToolId, isOn, optionNumber } from './switches'
import { UndoRow } from './undo-row'

const HOOK_TIMEOUT_MS = 150_000

/** The test command stops by itself before this. */
const testsTimeoutMs = () => optionNumber('tests.minutes') * 60_000 + 30_000

const TOOLS_BY_EVENT: Record<'PreToolUse' | 'PostToolUse' | 'Stop', ToolId[]> = {
  PreToolUse: ['command-guard', 'secret-guard', 'undo', 'tests'],
  PostToolUse: ['undo'],
  Stop: ['tests'],
}

/** `id` is missing where nobody can allow the call. */
export type Denial = { id?: string; reason: string }
export type UndoEntry = { id: string; files: number }

/** internal/toolhooks.Reply */
export type HookReply = { denied?: Denial; undo?: UndoEntry; continue?: string; notice?: string }

const denials = new Map<string, Denial>()
const undoEntries = new Map<string, UndoEntry>()

export async function runToolsHook($: EngineInterface, bin: string, event: keyof typeof TOOLS_BY_EVENT, input: Record<string, unknown>): Promise<HookReply> {
  if (!TOOLS_BY_EVENT[event].some(isOn)) return {}
  const timeoutMs = event === 'Stop' ? testsTimeoutMs() : HOOK_TIMEOUT_MS
  const { reply } = await runHunkyard($, bin, ['_tools-hook', '--host', 'claude', '--event', event], timeoutMs, JSON.stringify(input))
  return isRecord(reply) ? (reply as HookReply) : {}
}

/** What the agent reads. */
function denyText({ id, reason }: Denial, answer?: string) {
  const blocked = `Blocked by Hunkyard: ${reason}.`
  if (answer && answer !== ALLOW && answer !== KEEP) return `${blocked} The user answered: ${answer}`
  const stop = `${blocked} ${answer === KEEP ? 'The user kept it blocked. ' : ''}Stop here and let the user decide; do not try another way.`
  return id ? `${stop} Only they can allow this call once, with [allow once] under it or by running: ! hunkyard tools allow ${id}` : stop
}

function hookInputOf(call: ToolCallInput, session: string, cwd: string) {
  const { tool, tool_use_id, ...toolInput } = call as ToolCallInput & Record<string, unknown>
  return { session_id: session, cwd, tool_name: tool, tool_use_id, tool_input: toolInput }
}

/** The plugin's one tool.call hook: Claude Code allows one without a matcher. */
export function addToolHooks(on: On, bin: string) {
  on('tool.call', async ($, e, next) => {
    const id = e.tool_use_id ?? ''
    const input = hookInputOf(e, await $.session.id(), await $.session.cwd())
    let before = await runToolsHook($, bin, 'PreToolUse', input)
    let answer: string | undefined
    const denialId = before.denied?.id
    if (before.denied && denialId) {
      answer = await askToAllow($, before.denied.reason, () => void allowAndAskToRepeat($, bin, id, denialId))
      // Asked again, the guards use up the permission and undo records the call.
      if (answer === ALLOW && !(await grantCall($, bin, denialId))) before = await runToolsHook($, bin, 'PreToolUse', input)
    }
    if (before.denied) {
      denials.set(id, before.denied)
      return { deny: denyText(before.denied, answer) }
    }
    const ran = await next(e)
    const after = await runToolsHook($, bin, 'PostToolUse', input)
    if (after.undo) {
      undoEntries.set(id, after.undo)
      $.ui.invalidate('ui.render')
    }
    return ran
  })

  // A folded group draws no rows, and refused calls are folded.
  on('ui.render', { component: 'ToolGroup' }, ($, e, next) => {
    const hasRow = e.props.calls.some(({ tool_use_id: id = '' }) => denials.has(id) || undoEntries.has(id))
    return next(hasRow ? { ...e, props: { ...e.props, isExpanded: true } } : e)
  })

  on('ui.render', { component: 'ToolUse' }, async ($, e, next) => {
    const drawn = await next(e)
    const denial = denials.get(e.props.tool_use_id)
    const entry = undoEntries.get(e.props.tool_use_id)
    if (!denial && !entry) return drawn
    const { Box } = $.ui.resolve(e)
    return (
      <Box flexDirection="column">
        {drawn}
        {denial && DeniedRow($, e, bin, denial)}
        {entry && UndoRow($, e, bin, entry)}
      </Box>
    )
  })
}
