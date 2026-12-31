import type { EngineInterface, On, RenderInput } from 'claude-code'

import { openYard } from '../yard/hooks/register'
import { openHandoff } from './handoff'
import { isRecord, runHunkyard } from './hunkyard'
import { readSwitches } from './switches'
import { forgetInstalled, installUpdate, updatesShown } from './updates'

const PANE = 'hunkyard-tools-dashboard'
const TEST_TEXT = 'Hunkyard copy works'
/** Switching a tool on can install the plugin in several profiles. */
const SWITCH_TIMEOUT_MS = 5 * 60_000
const NAME_COLUMNS = 26
const CLAUDE_COLUMNS = 16

type State = { state: string; detail?: string; needs_setup?: boolean }
type Host = 'claude' | 'codex'
type Row = { id: string; name: string; optional: boolean; optional_in_codex: boolean; claude: State; codex: State }

const isState = (value: unknown): value is State => isRecord(value) && typeof value.state === 'string'

const isRow = (value: unknown): value is Row =>
  isRecord(value) && typeof value.id === 'string' && typeof value.name === 'string' && isState(value.claude) && isState(value.codex)

let rows: Row[] = []
let problem = ''
/** The switch being changed, by its button's key. */
let switching = ''
let clipboard: 'untested' | 'asking' | 'failed' = 'untested'

async function runTools($: EngineInterface, bin: string, argv: string[]) {
  const { failure, reply } = await runHunkyard($, bin, ['tools', ...argv, '--json'], SWITCH_TIMEOUT_MS)
  if (isRecord(reply) && Array.isArray(reply.tools)) rows = reply.tools.filter(isRow)
  problem = failure
}

/** Why tools do not work, once each: every tool of a host has the same reason. */
const problemDetails = () => [...new Set(rows.flatMap(({ claude, codex }) => [claude, codex]).flatMap(({ state, detail }) => (detail && state !== 'built in' ? [detail] : [])))]

async function testCopy($: EngineInterface, surface: string) {
  const result = await $.ui.copy({ text: TEST_TEXT, surface: surface as never })
  clipboard = result.isCopied ? 'asking' : 'failed'
  $.ui.invalidate('ui.render')
}

const stateOf = ({ state, detail, needs_setup }: State) => (needs_setup ? 'needs setup' : (state === 'built in' && detail) || state)

const isSwitchedOn = ({ state }: State) => state === 'on' || state === 'needs approval'

const hasSwitch = (row: Row, host: Host) => (host === 'codex' ? row.optional_in_codex : row.optional)

const switchKey = (row: Row, host: Host) => (host === 'codex' ? `${row.id}-codex` : row.id)

/** The review skill's command: its own name, or the one the hunkyard plugin gives it. */
const SKILL_COMMANDS = ['hunkyard', 'hunkyard:hunkyard']

let ownsHunkyardCommand = false

/** `/hunkyard` belongs to the skill; where nobody installed that, this plugin adds the command. */
export async function registerHunkyardCommand($: EngineInterface) {
  const others = (await $.command.list()).filter(({ plugin }) => plugin !== 'hunkyard-tools')
  ownsHunkyardCommand = !others.some(({ name }) => SKILL_COMMANDS.includes(name))
  if (ownsHunkyardCommand) {
    await $.command.register({ name: 'hunkyard', description: "hunkyard: open Hunkyard's tools or the Yard, or hand off to Codex", argumentHint: 'tools | yard | handoff', immediate: true })
  }
}

async function toggle($: EngineInterface, bin: string, switchesFile: string, row: Row, host: Host, surface: string) {
  if (switching) return
  const isTurningOn = !isSwitchedOn(row[host])
  switching = switchKey(row, host)
  $.ui.invalidate('ui.render')
  await runTools($, bin, [isTurningOn ? 'on' : 'off', row.id, ...(host === 'codex' ? ['--host', 'codex'] : [])])
  switching = ''
  await readSwitches($, switchesFile)
  if (row.id === 'copy' && host === 'claude') {
    clipboard = 'untested'
    if (isTurningOn && !problem) await testCopy($, surface)
  }
  $.ui.invalidate('ui.render')
}

function HostCell($: EngineInterface, e: RenderInput<'Pane'>, bin: string, switchesFile: string, row: Row, host: Host) {
  const { Button, Text } = $.ui.resolve(e)
  const key = switchKey(row, host)
  if (switching === key) return <Text dimColor>…</Text>
  if (!hasSwitch(row, host)) return <Text dimColor>{stateOf(row[host])}</Text>
  return (
    <Button
      key={key}
      variant={row[host].state === 'on' && !row[host].needs_setup ? 'primary' : undefined}
      label={stateOf(row[host])}
      onPress={press => toggle($, bin, switchesFile, row, host, press.surface)}
    />
  )
}

export function addDashboard(on: On, bin: string, switchesFile: string) {
  for (const command of SKILL_COMMANDS) {
    on('command.run', { command }, async ($, e, next) => {
      const word = e.args.trim()
      if (word === 'yard') return openYard($)
      if (word === 'handoff') return openHandoff($, bin)
      if (word !== 'tools') return ownsHunkyardCommand ? { text: 'Use /hunkyard tools, /hunkyard yard or /hunkyard handoff.' } : next(e)
      clipboard = 'untested'
      forgetInstalled()
      await runTools($, bin, [])
      await $.ui.open({ id: PANE, title: 'Hunkyard tools', focus: true, rows: 16 })
      $.ui.invalidate('ui.render')
      return { text: 'Hunkyard tools open.' }
    })
  }

  on('ui.render', { component: 'Pane', requestId: PANE }, ($, e) => {
    const { Box, Button, Text } = $.ui.resolve(e)
    const answer = (next: typeof clipboard) => () => {
      clipboard = next
      $.ui.invalidate('ui.render')
    }
    const updates = updatesShown()
    return (
      <Box flexDirection="column">
        <Box flexDirection="row">
          <Box width={NAME_COLUMNS} />
          <Box width={CLAUDE_COLUMNS}>
            <Text dimColor>Claude Code</Text>
          </Box>
          <Text dimColor>Codex</Text>
        </Box>
        {rows.map(row => (
          <Box key={row.id} flexDirection="row">
            <Box width={NAME_COLUMNS}>
              <Text>{row.name}</Text>
            </Box>
            <Box width={CLAUDE_COLUMNS}>{HostCell($, e, bin, switchesFile, row, 'claude')}</Box>
            {HostCell($, e, bin, switchesFile, row, 'codex')}
          </Box>
        ))}
        {problemDetails().map(detail => (
          <Text key={detail} dimColor>
            {detail}
          </Text>
        ))}
        {updates.rows.map(({ key, text, hasFailed, isRunning }) => (
          <Box key={key} flexDirection="column" marginTop={1}>
            <Text color={hasFailed ? 'error' : undefined}>{text}</Text>
            {isRunning ? (
              <Text dimColor>Updating…</Text>
            ) : (
              <Button key={key} variant="primary" label={hasFailed ? 'try again' : 'update'} onPress={() => installUpdate($, bin, key)} />
            )}
          </Box>
        ))}
        {updates.done.map(text => (
          <Text key={text} color="success">
            {text}
          </Text>
        ))}
        {problem && <Text color="error">{problem}</Text>}
        {rows.some(({ id, claude }) => id === 'copy' && claude.state === 'on') && clipboard !== 'asking' && (
          <Box marginTop={1}>
            <Button key="test-copy" label="test copy" onPress={press => testCopy($, press.surface)} />
          </Box>
        )}
        {clipboard === 'asking' && (
          <Box flexDirection="row" gap={2} marginTop={1}>
            <Text>{`Paste somewhere. Is it "${TEST_TEXT}"?`}</Text>
            <Button key="pasted" label="yes" onPress={answer('untested')} />
            <Button key="not-pasted" label="no" onPress={answer('failed')} />
          </Box>
        )}
        {clipboard === 'failed' && (
          <Box flexDirection="column" marginTop={1}>
            <Text>iTerm2: Settings &gt; General &gt; Selection &gt; Applications in terminal may access clipboard</Text>
            <Text>tmux: tmux set -s set-clipboard on</Text>
          </Box>
        )}
      </Box>
    )
  })
}
