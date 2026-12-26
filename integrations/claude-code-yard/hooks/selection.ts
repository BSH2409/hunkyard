// What the view selects from the inventory, and why a rule refuses a key.
// Shared by the reducers and the drawing; mirrors internal/yardtui/model.go.

import type { ComplianceFilter, Form, Inventory, InventoryObservation, InventoryPack, InventoryRule, Mode, RuleGrades, Scope, StatusFilter, Suggestion, ViewState } from '../types'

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

/** How often graded edits holding a rule followed it; mirrors internal/yardtui/health.go. */
export type Compliance = 'ungraded' | 'good' | 'warn' | 'attention'

/** Graded edits it takes before a rule's compliance means anything, and the shares below which its row is tinted. */
const COMPLIANCE_MINIMUM = 3
export const COMPLIANCE_GOOD_SHARE = 0.8
const COMPLIANCE_WARN_SHARE = 0.5

/** The share of graded edits holding the rule that followed it, and their count; share is null below the minimum. */
export function complianceOf(graded: RuleGrades | undefined): { share: number | null; edits: number; band: Compliance } {
  const followed = graded?.followed ?? 0
  const edits = Math.trunc(followed + (graded?.ignored ?? 0))
  if (edits < COMPLIANCE_MINIMUM) return { share: null, edits, band: 'ungraded' }
  const share = followed / (followed + graded!.ignored)
  return { share, edits, band: share < COMPLIANCE_WARN_SHARE ? 'attention' : share < COMPLIANCE_GOOD_SHARE ? 'warn' : 'good' }
}

export const COMPLIANCE_FILTERS: { name: ComplianceFilter; matches: (band: Compliance) => boolean }[] = [
  { name: 'all', matches: () => true },
  { name: 'needs attention', matches: band => band === 'warn' || band === 'attention' },
  { name: 'followed', matches: band => band === 'good' },
  { name: 'ungraded', matches: band => band === 'ungraded' },
]

export const usefulCount = (rule: InventoryRule) => rule.graded?.useful ?? 0

export const KIND_LABELS: Record<string, string> = {
  conflict: 'CONFLICT',
  duplicate: 'DUPLICATE',
  observation: 'PENDING',
  stale_candidate: 'STALE',
}

export const statusFilterOf = (view: ViewState) => STATUS_FILTERS.find(filter => filter.name === view.statusFilter) ?? STATUS_FILTERS[0]!

/** Sorts global first and a repository by its short name; the full key keeps two repositories of one name apart. */
const groupKey = (scope: Scope) => (scope.kind === 'global' ? '' : `${repoShortName(scope.repoKey)}\0${scope.repoKey}`)

const byGroup = (a: InventoryRule, b: InventoryRule) => {
  const [x, y] = [groupKey(scopeOf(a)), groupKey(scopeOf(b))]
  return x < y ? -1 : x > y ? 1 : 0
}

const frameRuleOrder = Symbol('frameRuleOrder')
type RulesFrame = ViewState & { [frameRuleOrder]?: InventoryRule[] }

export function prepareRulesFrame(inventory: Inventory, view: ViewState): ViewState {
  if (view.tab !== 'rules') return view
  const frame: RulesFrame = { ...view, [frameRuleOrder]: visibleRules(inventory, view) }
  return frame
}

/** The rules the filters show, grouped by scope in the order the list shows the groups. */
export function visibleRules(inventory: Inventory, view: RulesFrame): InventoryRule[] {
  if (view[frameRuleOrder]) return view[frameRuleOrder]
  const status = statusFilterOf(view)
  const query = view.search.toLowerCase()
  return inventory.rules
    .filter(
      rule =>
        status.matches(rule) &&
        (view.scopeFilter === '' ||
          (view.scopeFilter === 'global' && rule.scope_kind === 'global') ||
          (rule.scope_kind === 'repository' && rule.repo_key === view.scopeFilter)) &&
        (view.surfaceFilter === '' || rule.surfaces.includes(view.surfaceFilter)) &&
        (view.packFilter === '' || rule.pack === view.packFilter) &&
        (view.layerFilter === '' || rule.layer === view.layerFilter) &&
        (COMPLIANCE_FILTERS.find(filter => filter.name === view.complianceFilter) ?? COMPLIANCE_FILTERS[0]!).matches(complianceOf(rule.graded).band) &&
        (rule.directive.toLowerCase().includes(query) || rule.id.toLowerCase().includes(query)),
    )
    .sort((a, b) => byGroup(a, b) || (view.byUseful ? usefulCount(b) - usefulCount(a) : 0))
}

export const selectedRule = (inventory: Inventory, view: ViewState): InventoryRule | undefined => visibleRules(inventory, view)[view.ruleCursor]

export const selectedPack = (inventory: Inventory, view: ViewState): InventoryPack | undefined => inventory.packs[view.packCursor]

export const selectedSuggestion = (inventory: Inventory, view: ViewState): Suggestion | undefined => inventory.suggestions[view.suggestionCursor]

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

/** Every pack some rule comes from, sorted. */
export const packsInUse = (inventory: Inventory) => sortedUnique(inventory.rules.flatMap(rule => (rule.pack ? [rule.pack] : [])))

/** Every selection layer some rule ranks in, sorted. */
export const layersInUse = (inventory: Inventory) => sortedUnique(inventory.rules.flatMap(rule => (rule.layer ? [rule.layer] : [])))

/** A pack as the Yard names it: its emoji and title, or its name. */
export const packTitle = (pack: InventoryPack) => [pack.emoji, pack.title].filter(Boolean).join(' ') || pack.name

/** The pack filter's value as the Yard names it. */
export function packName(inventory: Inventory, name: string): string {
  const pack = inventory.packs.find(one => one.name === name)
  return pack ? packTitle(pack) : name || 'all'
}

/** A selection layer in words, or "all". */
export const layerName = (layer: string) => layer.replaceAll('_', ' ') || 'all'

/** Why a pack rule does not reach sessions here, in words. */
export const NOT_DELIVERED_TEXT: Record<string, string> = {
  muted: 'muted',
  pack_not_active_here: 'its pack does not reach this repository',
  displaced_by_personal: 'a personal rule hides it',
}

/** Modes whose keys type into the draft. */
export const TEXT_MODES = new Set<Mode>(['search', 'editDirective', 'mergeDirective', 'newRuleDirective', 'examplePrefer', 'exampleAvoid'])

/** The text modes of an example's two sides, each up to EXAMPLE_LIMIT characters. */
export const EXAMPLE_MODES = new Set<Mode>(['examplePrefer', 'exampleAvoid'])

/** The most characters one side of an example may have (preferences.MaxExampleRunes). */
export const EXAMPLE_LIMIT = 160

/** The most characters a directive may have (internal/yardtui maxDirectiveRunes). */
export const DIRECTIVE_LIMIT = 240

/** A draft's length as the engine counts it: whitespace runs as one space, the ends trimmed. */
export const draftLength = (draft: string) => [...draft.trim().replace(/\s+/g, ' ')].length

/** The example form's choice, in chooser order. */
export const EXAMPLE_CHOICES = ['Change the example', 'Remove the example']

/** Modes that show a surfaces checklist. */
export const SURFACE_MODES = new Set<Mode>(['surfaces', 'newRuleSurfaces'])

/** How many options the open chooser has; a confirmation has Yes and No. */
export function choiceCount(mode: Mode, form: Form): number {
  if (mode === 'confirm') return 2
  if (mode === 'mergeRetain') return form.members.length
  if (mode === 'exampleChoice') return EXAMPLE_CHOICES.length
  if (SURFACE_MODES.has(mode)) return form.options.length
  return form.scopes.length
}

// ── Cursors ─────────────────────────────────────────────────────────────

const PAGE_STEP = 10

export function movedCursor(cursor: number, count: number, key: string): number {
  switch (key) {
    case 'j':
    case 'down':
      return clamped(cursor + 1, count)
    case 'k':
    case 'up':
      return clamped(cursor - 1, count)
    case 'pgdn':
      return clamped(cursor + PAGE_STEP, count)
    case 'pgup':
      return clamped(cursor - PAGE_STEP, count)
    case 'home':
      return 0
    case 'end':
      return clamped(count - 1, count)
  }
  return clamped(cursor, count)
}

export const clamped = (cursor: number, count: number) => Math.max(0, Math.min(cursor, count - 1))

/** A sorted copy of values with value added or removed. */
export const toggled = (values: readonly string[], value: string) => (values.includes(value) ? values.filter(one => one !== value) : sortedUnique([...values, value]))
