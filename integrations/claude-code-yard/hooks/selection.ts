// What the view selects from the inventory, and which keys apply to it.
// Shared by the key reducer (model.ts) and the drawing (lines.ts); mirrors
// internal/yardtui/model.go and hints.go.

import type { Form, Inventory, InventoryObservation, InventoryRule, Mode, Scope, StatusFilter, Suggestion, ViewState } from '../types'

export const READ_ONLY_MESSAGE = 'imported rules are read-only'

/** A rule retired or merged into another is not live. */
export const isLive = (rule: InventoryRule) => rule.status !== 'superseded'

const hasStatus =
  (...statuses: string[]) =>
  (rule: InventoryRule) =>
    statuses.includes(rule.status)

export const STATUS_FILTERS: { name: StatusFilter; matches: (rule: InventoryRule) => boolean }[] = [
  { name: 'live', matches: isLive },
  { name: 'candidate', matches: hasStatus('candidate', 'dormant') },
  { name: 'active', matches: hasStatus('active') },
  { name: 'core', matches: hasStatus('core') },
  { name: 'retired', matches: rule => !isLive(rule) },
  { name: 'all', matches: () => true },
]

/** The keys a rule takes, in hint order; ' ' is space. */
export const RULE_KEYS = ['a', 'g', 'e', 's', 'p', 'x', 'u', ' ', 'm']

export const RULE_KEY_LABELS: Record<string, string> = {
  a: 'accept',
  g: 'rescope',
  e: 'edit',
  s: 'surfaces',
  p: 'pin',
  x: 'retire',
  u: 'restore',
  ' ': 'mark',
  m: 'merge',
}

/** The keys each inbox kind takes; `A` asks Claude about any of them. */
export const INBOX_KEYS: { kind: Suggestion['kind']; key: string; label: string }[] = [
  { kind: 'conflict', key: 'c', label: 'keep selected' },
  { kind: 'conflict', key: 'tab', label: 'next member' },
  { kind: 'duplicate', key: 'm', label: 'merge' },
  { kind: 'duplicate', key: 'd', label: 'keep separate' },
  { kind: 'observation', key: 'n', label: 'new rule' },
  { kind: 'observation', key: 'i', label: 'ignore' },
  { kind: 'stale_candidate', key: 'a', label: 'accept' },
  { kind: 'stale_candidate', key: 'x', label: 'retire' },
]

export const ASK_KEY = { key: 'A', label: 'ask Claude' }

export const KIND_LABELS: Record<string, string> = {
  conflict: 'CONFLICT',
  duplicate: 'DUPLICATE',
  observation: 'PENDING',
  stale_candidate: 'STALE',
}

export function visibleRules(inventory: Inventory, view: ViewState): InventoryRule[] {
  const status = STATUS_FILTERS.find(filter => filter.name === view.statusFilter) ?? STATUS_FILTERS[0]!
  const query = view.search.toLowerCase()
  return inventory.rules.filter(
    rule =>
      status.matches(rule) &&
      (view.scopeFilter === '' ||
        (view.scopeFilter === 'global' && rule.scope_kind === 'global') ||
        (rule.scope_kind === 'repository' && rule.repo_key === view.scopeFilter)) &&
      (view.surfaceFilter === '' || rule.surfaces.includes(view.surfaceFilter)) &&
      (rule.directive.toLowerCase().includes(query) || rule.id.toLowerCase().includes(query)),
  )
}

export const selectedRule = (inventory: Inventory, view: ViewState): InventoryRule | undefined => visibleRules(inventory, view)[view.ruleCursor]

export const selectedSuggestion = (inventory: Inventory, view: ViewState): Suggestion | undefined => inventory.suggestions[view.inboxCursor]

export const ruleById = (inventory: Inventory, id: string): InventoryRule | undefined => inventory.rules.find(rule => rule.id === id)

export const observationById = (inventory: Inventory, id: string): InventoryObservation | undefined =>
  inventory.observations.find(observation => observation.id === id)

/** The one rule of a stale-candidate suggestion. */
export const onlyRule = (inventory: Inventory, suggestion: Suggestion): InventoryRule | undefined =>
  suggestion.rule_ids.length === 1 ? ruleById(inventory, suggestion.rule_ids[0]!) : undefined

/** Why a rule refuses a key, or '' when it takes it. */
export function ruleKeyRefusal(rule: InventoryRule, key: string): string {
  if (!rule.is_editable) return READ_ONLY_MESSAGE
  if (key === 'a' && rule.status !== 'candidate' && rule.status !== 'dormant') return 'Only candidate or dormant rules can be accepted.'
  if (key === 'u' && (rule.status !== 'superseded' || rule.superseded_by)) return 'Only a rule you retired can be restored.'
  if (key !== 'a' && key !== 'u' && rule.status === 'superseded') return 'This rule is retired or merged into another.'
  return ''
}

export const scopeOf = (rule: InventoryRule): Scope => ({ kind: rule.scope_kind, repoKey: rule.repo_key ?? '' })

export const sameScope = (a: Scope, b: Scope) => a.kind === b.kind && a.repoKey === b.repoKey

/** Global, then each known repository. */
export const scopeChoices = (inventory: Inventory): Scope[] => [
  { kind: 'global', repoKey: '' },
  ...inventory.repositories.map(repoKey => ({ kind: 'repository' as const, repoKey })),
]

export const scopeName = (scope: Scope) => (scope.kind === 'global' ? 'global' : repoShortName(scope.repoKey))

/** Drops the "-<12 hex>" digest a repository key ends with. */
export function repoShortName(repoKey: string): string {
  const match = /^(.*)-([0-9a-f]{12})$/.exec(repoKey)
  return match ? match[1]! : repoKey
}

export const sortedUnique = (values: readonly string[]) => [...new Set(values)].sort()

/** A space is shown as the word. */
export const keyDisplay = (key: string) => (key === ' ' ? 'space' : key)

/** Modes whose keys type into the draft. */
export const TEXT_MODES = new Set<Mode>(['search', 'editDirective', 'mergeDirective', 'newRuleDirective'])

/** Modes that show a surfaces checklist. */
export const SURFACE_MODES = new Set<Mode>(['surfaces', 'newRuleSurfaces'])

/** How many options the open chooser has. */
export function choiceCount(mode: Mode, form: Form): number {
  if (mode === 'mergeRetain') return form.members.length
  if (SURFACE_MODES.has(mode)) return form.options.length
  return form.scopes.length
}
