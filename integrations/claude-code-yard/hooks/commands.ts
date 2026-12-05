// What an operation runs and what `A` and `P` ask: the arguments after
// `hunkyard preferences` (internal/preferences/curation_cli.go, and
// pack_cli.go for mute, unmute, enable and disable) and the
// prompts that ask the session's model to judge an inbox item or to polish
// the rules of a scope.

import type { CommandOp, ExampleChange, Inventory, InventoryRule, Suggestion } from '../types'
import { KIND_LABELS, observationById, repoShortName, ruleById, scopeName } from './selection'
import { plural } from './text'

const scopeFlags = (scope: 'global' | 'repository', repoKey?: string) => ['--scope', scope, ...(scope === 'repository' && repoKey ? ['--repo-key', repoKey] : [])]

const surfaceFlags = (surfaces: string[]) => surfaces.flatMap(surface => ['--surface', surface])

const exampleFlags = (change: ExampleChange) =>
  change.example ? ['--prefer', change.example.prefer, '--avoid', change.example.avoid] : change.noExample ? ['--no-example'] : []

/** The arguments after `hunkyard preferences` that run op. */
export function argvOf(op: CommandOp): string[] {
  switch (op.type) {
    case 'edit':
      return ['edit', op.id, ...(op.directive !== undefined ? ['--directive', op.directive] : []), ...surfaceFlags(op.surfaces ?? []), ...exampleFlags(op)]
    case 'rescope':
      return ['rescope', op.id, ...scopeFlags(op.scope, op.repoKey)]
    case 'merge':
      return [
        'merge',
        '--into',
        op.into,
        ...op.from.flatMap(id => ['--from', id]),
        ...(op.directive !== undefined ? ['--directive', op.directive] : []),
        ...(op.scope ? scopeFlags(op.scope, op.repoKey) : []),
        ...exampleFlags(op),
      ]
    case 'separate':
      return ['separate', ...op.ids]
    case 'mute':
    case 'unmute':
      return ['pack', op.type, op.pack, op.id]
    case 'enable':
    case 'disable':
      return ['pack', op.type, op.pack]
    case 'create':
      // Without --from the engine adds the rule by hand, as the terminal's n does.
      return ['create', ...(op.from ? ['--from', op.from] : []), '--directive', op.directive, ...scopeFlags(op.scope, op.repoKey), ...surfaceFlags(op.surfaces), ...exampleFlags(op)]
  }
  return [op.type, op.id]
}

// ── Asking Claude ───────────────────────────────────────────────────────

const ASK_RULE = 'Do not run hunkyard preferences commands that change rules; I will apply your recommendation in the Yard pane.'

function ruleSummary(rule: InventoryRule): string {
  const scope = rule.scope_kind === 'global' ? 'global' : `repository ${repoShortName(rule.repo_key ?? '')}`
  const explicit = rule.explicit > 0 ? `, ${rule.explicit} explicit` : ''
  const surfaces = rule.surfaces.join(', ') || 'none'
  return `- ${rule.id} (${rule.status}, ${scope}; surfaces: ${surfaces}; seen ${plural(rule.observations, 'time')} in ${plural(rule.sessions, 'session')}${explicit}): "${rule.directive}"`
}

const QUESTIONS: Record<Suggestion['kind'], string> = {
  duplicate:
    'Are these really the same rule? Recommend one of two things: merge them, saying which rule to keep, the exact wording of the merged directive and its scope (global or one repository), or keep them separate. Explain why in a sentence or two.',
  conflict:
    'These rules contradict each other. Recommend which one to keep (the others are retired), or say if they should instead be merged into one rule, with its exact wording and scope (global or one repository). Explain why in a sentence or two.',
  observation:
    'Should this observation become a rule? Recommend either creating one, with the exact wording of the directive, its scope (global or this repository) and the surfaces it loads on, or ignoring it. Explain why in a sentence or two.',
  stale_candidate:
    'Recommend accepting this candidate (it then loads as an active rule) or retiring it, and say if its wording or scope (global or one repository) should change first. Explain why in a sentence or two.',
}

/** What the prompt says of one inbox item: what it is, its rules or observation, and the question for its kind. */
function itemLines(inventory: Inventory, suggestion: Suggestion): string[] {
  const lines = [`Preference Yard inbox item ${suggestion.key} (${KIND_LABELS[suggestion.kind] ?? suggestion.kind}). ${suggestion.reason}`.trim(), '']
  for (const id of suggestion.rule_ids) {
    const rule = ruleById(inventory, id)
    lines.push(rule ? ruleSummary(rule) : `- ${id} (no longer in the inventory)`)
  }
  if (suggestion.kind === 'observation') {
    const observation = observationById(inventory, suggestion.observation_id ?? '')
    const where = observation?.repo_key ? `in repository ${repoShortName(observation.repo_key)}` : 'with no repository'
    lines.push(`Observation ${suggestion.observation_id ?? ''}, captured ${where}: "${observation?.excerpt ?? ''}"`)
    lines.push(`Surfaces to choose from: ${inventory.surfaces.join(', ')}.`)
  }
  if (suggestion.kind === 'stale_candidate' && suggestion.age_days !== undefined) {
    lines.push(`It has not changed in ${plural(suggestion.age_days, 'day')}.`)
  }
  if (suggestion.kind === 'duplicate' && suggestion.retain_id) {
    const scope = suggestion.scope_kind ? scopeName({ kind: suggestion.scope_kind, repoKey: suggestion.repo_key ?? '' }) : 'its own'
    lines.push('', `The Yard proposes keeping ${suggestion.retain_id} with scope ${scope}.`)
  }
  lines.push('', QUESTIONS[suggestion.kind] ?? 'Recommend what to do with this item.')
  return lines
}

/**
 * The prompt `A` submits for the inbox items with these keys: one item's
 * question, or with several (the marked items) each item's in turn; the
 * keys no longer in the inbox are left out, and with none it is ''.
 */
export function askPromptOf(inventory: Inventory, ...suggestionKeys: string[]): string {
  const suggestions = suggestionKeys.flatMap(key => inventory.suggestions.filter(one => one.key === key))
  if (suggestions.length === 0) {
    return ''
  }
  if (suggestions.length === 1) {
    return [...itemLines(inventory, suggestions[0]!), '', ASK_RULE].join('\n')
  }
  const items = suggestions.flatMap((suggestion, at) => [...(at > 0 ? ['', '---', ''] : []), ...itemLines(inventory, suggestion)])
  const intro = `I marked ${suggestions.length} inbox items in the Preference Yard. Answer each one in turn, under its key.`
  return [intro, '', ...items, '', ASK_RULE].join('\n')
}

/**
 * The prompt `P` submits: polish, with the polish skill, the developer's own
 * live rules of the scope the Rules tab shows ('' is every scope). It is ''
 * when the scope has none.
 */
export function polishPromptOf(inventory: Inventory, scope: string): string {
  const own = inventory.rules.filter(
    rule => rule.is_editable && rule.status !== 'superseded' && (scope === '' || (scope === 'global' ? rule.scope_kind === 'global' : rule.repo_key === scope)),
  )
  if (own.length === 0) {
    return ''
  }
  const scopes = new Set(own.map(rule => rule.repo_key ?? '')).size
  const what =
    scope === ''
      ? `all of them, ${plural(own.length, 'rule')} in ${plural(scopes, 'scope')}`
      : scope === 'global'
        ? `the global rules only, ${plural(own.length, 'rule')}`
        : `the rules of repository ${repoShortName(scope)} only (repo_key ${scope}), ${plural(own.length, 'rule')}`
  return [
    `Polish my Hunkyard preference rules with the hunkyard-preferences-polish skill: ${what}.`,
    '',
    'Read them with `hunkyard preferences list --json`. For each merge or rewording the skill and its rule-writing convention call for, give the rules as they are, the new wording, the reason and the exact command.',
    '',
    ASK_RULE,
  ].join('\n')
}
