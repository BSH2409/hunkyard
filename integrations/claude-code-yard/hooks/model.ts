// The Yard pane's pure model: the view state, the key reducer, the command
// line an operation runs, and the prompt `A` sends. It mirrors the terminal
// Yard (internal/yardtui) key for key; the drawing is in lines.ts.

import type { Form, FormKind, Inventory, InventoryObservation, InventoryRule, Mode, Op, Scope, Suggestion, ViewState } from '../types'
import {
  RULE_KEYS,
  STATUS_FILTERS,
  SURFACE_MODES,
  TEXT_MODES,
  choiceCount,
  keyDisplay,
  observationById,
  onlyRule,
  ruleById,
  ruleKeyRefusal,
  sameScope,
  scopeChoices,
  scopeOf,
  selectedRule,
  selectedSuggestion,
  sortedUnique,
  visibleRules,
} from './selection'

export { visibleRules } from './selection'
export { errorLinesOf, linesOf } from './lines'
export { argvOf, askPromptOf } from './commands'

export const EMPTY_INVENTORY: Inventory = {
  generation_id: '',
  rules: [],
  observations: [],
  suggestions: [],
  repositories: [],
  surfaces: [],
  core_load: [],
}

const PAGE_STEP = 10

const NAMED_KEYS = new Set(['up', 'down', 'pgup', 'pgdn', 'home', 'end', 'enter', 'esc', 'backspace', 'tab'])

const DECLINED: Partial<Record<FormKind, string>> = {
  retire: 'Rule not retired.',
  merge: 'Rules not merged.',
  create: 'Rule not created.',
}

const GONE_RULE = 'This rule is gone; press r to reload.'

export function initialView(): ViewState {
  return {
    tab: 'inbox',
    inboxCursor: 0,
    ruleCursor: 0,
    member: 0,
    statusFilter: 'live',
    scopeFilter: '',
    surfaceFilter: '',
    search: '',
    marked: [],
    mode: 'browse',
    draft: '',
    form: null,
    message: '',
  }
}

// ── Inventory ───────────────────────────────────────────────────────────

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)

/** A list the engine may print as null (a nil Go slice) comes back as []. */
const listOf = <T>(value: unknown): T[] => (Array.isArray(value) ? (value as T[]) : [])

/** The inventory `hunkyard preferences list --json` printed, or null for anything else. */
export function parseInventory(stdout: string): Inventory | null {
  let value: unknown
  try {
    value = JSON.parse(stdout)
  } catch {
    return null
  }
  if (!isRecord(value) || !Array.isArray(value.rules) || !Array.isArray(value.suggestions)) {
    return null
  }
  return {
    generation_id: typeof value.generation_id === 'string' ? value.generation_id : '',
    rules: value.rules.filter(isRecord).map(rule => ({
      ...(rule as unknown as InventoryRule),
      surfaces: listOf(rule.surfaces),
      examples: listOf(rule.examples),
      conflicts_with: listOf(rule.conflicts_with),
      guard_ids: listOf(rule.guard_ids),
    })),
    observations: listOf<Record<string, unknown>>(value.observations)
      .filter(isRecord)
      .map(observation => ({ ...(observation as unknown as InventoryObservation), suggested_surfaces: listOf(observation.suggested_surfaces) })),
    suggestions: value.suggestions.filter(isRecord).map(suggestion => ({ ...(suggestion as unknown as Suggestion), rule_ids: listOf(suggestion.rule_ids) })),
    repositories: listOf(value.repositories),
    surfaces: listOf(value.surfaces),
    core_load: listOf(value.core_load),
  }
}

/** Fits the view to a newly read inventory: cursors clamped, marks of vanished rules dropped. */
export function reconcile(view: ViewState, inventory: Inventory): ViewState {
  const ids = new Set(inventory.rules.map(rule => rule.id))
  const inboxCursor = clamped(view.inboxCursor, inventory.suggestions.length)
  const members = inventory.suggestions[inboxCursor]?.rule_ids.length ?? 0
  return {
    ...view,
    inboxCursor,
    ruleCursor: clamped(view.ruleCursor, visibleRules(inventory, view).length),
    member: clamped(view.member, members),
    marked: view.marked.filter(id => ids.has(id)),
  }
}

// ── Keys ────────────────────────────────────────────────────────────────

type Result = { view: ViewState; op: Op | null }

const none = (view: ViewState): Result => ({ view, op: null })

/** More than one character and not a key name: text the host pasted. */
const isPaste = (key: string) => [...key].length > 1 && !NAMED_KEYS.has(key)

/**
 * Applies one key (see KeyName in types) and returns the next view and the
 * operation the key decided, if any. The view it is given is not changed.
 */
export function reduceKey(view: ViewState, inventory: Inventory, key: string): Result {
  if (isPaste(key) && !TEXT_MODES.has(view.mode)) {
    return none(view)
  }
  const cleared = { ...view, message: '' }
  if (view.mode === 'help') {
    return none({ ...cleared, mode: 'browse' })
  }
  if (view.mode !== 'browse') {
    return reduceForm(cleared, inventory, key)
  }
  return reduceBrowse(cleared, inventory, key)
}

function reduceBrowse(view: ViewState, inventory: Inventory, key: string): Result {
  switch (key) {
    case 'r':
      return { view, op: { type: 'reload' } }
    case '?':
      return none({ ...view, mode: 'help' })
    case '1':
      return none({ ...view, tab: 'inbox' })
    case '2':
      return none({ ...view, tab: 'rules' })
    case 'j':
    case 'down':
    case 'k':
    case 'up':
    case 'pgdn':
    case 'pgup':
    case 'home':
    case 'end':
      if (view.tab === 'inbox') {
        return none({ ...view, inboxCursor: movedCursor(view.inboxCursor, inventory.suggestions.length, key), member: 0 })
      }
      return none({ ...view, ruleCursor: movedCursor(view.ruleCursor, visibleRules(inventory, view).length, key) })
  }
  return view.tab === 'rules' ? reduceRules(view, inventory, key) : reduceInbox(view, inventory, key)
}

function reduceRules(view: ViewState, inventory: Inventory, key: string): Result {
  switch (key) {
    case 't': {
      const at = STATUS_FILTERS.findIndex(filter => filter.name === view.statusFilter)
      return none({ ...view, statusFilter: STATUS_FILTERS[(at + 1) % STATUS_FILTERS.length]!.name, ruleCursor: 0 })
    }
    case 'o':
      return none({ ...view, scopeFilter: nextOption(['', 'global', ...inventory.repositories], view.scopeFilter), ruleCursor: 0 })
    case 'f':
      return none({ ...view, surfaceFilter: nextOption(['', ...surfacesInUse(inventory)], view.surfaceFilter), ruleCursor: 0 })
    case '/':
      return none({ ...view, mode: 'search', form: blankForm('search'), draft: view.search })
  }
  if (!RULE_KEYS.includes(key)) {
    return none({ ...view, message: doesNothing(key) })
  }
  const rule = selectedRule(inventory, view)
  if (!rule) {
    return none({ ...view, message: 'No rule is selected.' })
  }
  return reduceRule(view, inventory, rule, key)
}

function reduceRule(view: ViewState, inventory: Inventory, rule: InventoryRule, key: string): Result {
  const refusal = ruleKeyRefusal(rule, key)
  if (refusal) {
    return none({ ...view, message: refusal })
  }
  switch (key) {
    case 'a':
      return { view, op: { type: 'accept', id: rule.id } }
    case 'p':
      return { view, op: { type: rule.is_pinned ? 'unpin' : 'pin', id: rule.id } }
    case 'u':
      return { view, op: { type: 'restore', id: rule.id } }
    case 'x':
      return none({ ...view, mode: 'confirm', form: { ...blankForm('retire'), ruleId: rule.id } })
    case 'e':
      return none({ ...view, mode: 'editDirective', form: { ...blankForm('edit'), ruleId: rule.id }, draft: rule.directive })
    case 's':
      return none({
        ...view,
        mode: 'surfaces',
        form: { ...blankForm('surfaces'), ruleId: rule.id, options: [...inventory.surfaces], checked: sortedUnique(rule.surfaces) },
      })
    case 'g': {
      const scopes = scopeChoices(inventory)
      return none({ ...view, mode: 'rescope', form: { ...blankForm('rescope'), ruleId: rule.id, scopes, choice: scopeIndex(scopes, scopeOf(rule)) } })
    }
    case ' ':
      return none({ ...view, marked: toggled(view.marked, rule.id) })
    case 'm':
      return none(startMarkedMerge(view, inventory))
  }
  return none(view)
}

function reduceInbox(view: ViewState, inventory: Inventory, key: string): Result {
  const suggestion = selectedSuggestion(inventory, view)
  if (!suggestion) {
    return none({ ...view, message: 'The inbox is empty.' })
  }
  if (key === 'A') {
    return { view, op: { type: 'ask', key: suggestion.key } }
  }
  switch (`${suggestion.kind} ${key}`) {
    case 'stale_candidate a':
    case 'stale_candidate x': {
      const rule = onlyRule(inventory, suggestion)
      return rule ? reduceRule(view, inventory, rule, key) : none({ ...view, message: GONE_RULE })
    }
    case 'conflict tab':
      return none({ ...view, member: (view.member + 1) % Math.max(1, suggestion.rule_ids.length) })
    case 'conflict c': {
      const kept = suggestion.rule_ids[view.member]
      return kept ? { view, op: { type: 'resolve', id: kept } } : none(view)
    }
    case 'duplicate m': {
      const prefill: Scope | null = suggestion.scope_kind ? { kind: suggestion.scope_kind, repoKey: suggestion.repo_key ?? '' } : null
      return none(startMerge(view, inventory, suggestion.rule_ids, suggestion.retain_id ?? '', prefill))
    }
    case 'duplicate d':
      return { view, op: { type: 'separate', ids: [...suggestion.rule_ids] } }
    case 'observation n':
      return none(startCreate(view, inventory, suggestion.observation_id ?? ''))
    case 'observation i':
      return { view, op: { type: 'ignore', id: suggestion.observation_id ?? '' } }
  }
  return none({ ...view, message: doesNothing(key) })
}

function doesNothing(key: string): string {
  return `${keyDisplay(key)} does nothing here; press ? for help.`
}

// ── Forms ───────────────────────────────────────────────────────────────

function blankForm(kind: FormKind): Form {
  return { kind, ruleId: '', observationId: '', members: [], retainedId: '', scopes: [], options: [], checked: [], choice: 0, directive: '', scope: null, fromMarks: false }
}

const closed = (view: ViewState): ViewState => ({ ...view, mode: 'browse', form: null, draft: '' })

const finished = (view: ViewState, op: Op): Result => ({ view: closed(view), op })

function reduceForm(view: ViewState, inventory: Inventory, key: string): Result {
  const form = view.form
  if (!form || key === 'esc') {
    return none(closed(view))
  }
  if (TEXT_MODES.has(view.mode)) {
    return reduceEditor(view, inventory, key)
  }
  if (view.mode === 'confirm') {
    if (key === 'y') return advance(view, inventory, form)
    if (key === 'n') return none({ ...closed(view), message: DECLINED[form.kind] ?? '' })
    return none(view)
  }
  if (key === 'enter') {
    return advance(view, inventory, form)
  }
  if (key === ' ' && SURFACE_MODES.has(view.mode) && form.options.length > 0) {
    return none({ ...view, form: { ...form, checked: toggled(form.checked, form.options[form.choice]!) } })
  }
  return none({ ...view, form: { ...form, choice: movedCursor(form.choice, choiceCount(view.mode, form), key) } })
}

function reduceEditor(view: ViewState, inventory: Inventory, key: string): Result {
  if (key === 'enter') {
    return advance(view, inventory, view.form!)
  }
  if (key === 'backspace') {
    return none({ ...view, draft: [...view.draft].slice(0, -1).join('') })
  }
  if (NAMED_KEYS.has(key)) {
    return none(view)
  }
  return none({ ...view, draft: view.draft + key.replace(/\p{C}/gu, '') })
}

/** Confirms the current step: ends the form with an op or moves it to its next step. */
function advance(view: ViewState, inventory: Inventory, form: Form): Result {
  const directive = view.draft.trim()
  if (TEXT_MODES.has(view.mode) && view.mode !== 'search' && directive === '') {
    return none({ ...view, message: 'A directive cannot be empty.' })
  }
  if (SURFACE_MODES.has(view.mode) && form.checked.length === 0) {
    return none({ ...view, message: 'Choose at least one surface.' })
  }
  const next = (mode: Mode, changes: Partial<Form>) => none({ ...view, mode, form: { ...form, ...changes } })

  switch (view.mode) {
    case 'search':
      return none({ ...closed(view), search: view.draft, ruleCursor: 0 })
    case 'editDirective':
      return finished(view, { type: 'edit', id: form.ruleId, directive })
    case 'surfaces':
      return finished(view, { type: 'edit', id: form.ruleId, surfaces: [...form.checked] })
    case 'rescope': {
      const chosen = form.scopes[form.choice]!
      return finished(view, { type: 'rescope', id: form.ruleId, scope: chosen.kind, ...repoKeyOf(chosen) })
    }
    case 'mergeRetain': {
      const retained = ruleById(inventory, form.members[form.choice] ?? '')
      if (!retained) return none({ ...closed(view), message: GONE_RULE })
      return none({ ...view, mode: 'mergeDirective', form: { ...form, retainedId: retained.id }, draft: retained.directive })
    }
    case 'mergeDirective': {
      const retained = ruleById(inventory, form.retainedId)
      if (!retained) return none({ ...closed(view), message: GONE_RULE })
      const scope = form.scope ?? scopeOf(retained)
      return next('mergeScope', { directive, scope, choice: scopeIndex(form.scopes, scope) })
    }
    case 'mergeScope':
      return next('confirm', { scope: form.scopes[form.choice]! })
    case 'newRuleDirective':
      return next('newRuleScope', { directive })
    case 'newRuleScope':
      return next('newRuleSurfaces', { scope: form.scopes[form.choice]!, choice: 0 })
    case 'newRuleSurfaces':
      return next('confirm', {})
  }

  switch (form.kind) {
    case 'retire':
      return finished(view, { type: 'retire', id: form.ruleId })
    case 'merge':
      return finished({ ...view, marked: form.fromMarks ? [] : view.marked }, mergeOp(inventory, form))
  }
  const scope = form.scope ?? { kind: 'global', repoKey: '' }
  return finished(view, { type: 'create', from: form.observationId, directive: form.directive, scope: scope.kind, ...repoKeyOf(scope), surfaces: [...form.checked] })
}

/** A merge passes only what differs from the retained rule. */
function mergeOp(inventory: Inventory, form: Form): Op {
  const retained = ruleById(inventory, form.retainedId)
  const scope = form.scope ?? (retained ? scopeOf(retained) : { kind: 'global', repoKey: '' })
  return {
    type: 'merge',
    into: form.retainedId,
    from: form.members.filter(id => id !== form.retainedId),
    ...(!retained || form.directive !== retained.directive ? { directive: form.directive } : {}),
    ...(!retained || !sameScope(scope, scopeOf(retained)) ? { scope: scope.kind, ...repoKeyOf(scope) } : {}),
  }
}

const repoKeyOf = (scope: Scope) => (scope.kind === 'repository' ? { repoKey: scope.repoKey } : {})

function startMarkedMerge(view: ViewState, inventory: Inventory): ViewState {
  const members = inventory.rules.filter(rule => view.marked.includes(rule.id)).map(rule => rule.id)
  const started = startMerge(view, inventory, members, '', null)
  return started.form ? { ...started, form: { ...started.form, fromMarks: true } } : started
}

/** Opens the merge form with retainId chosen; a null prefill scope means the retained rule's. */
function startMerge(view: ViewState, inventory: Inventory, members: string[], retainId: string, prefill: Scope | null): ViewState {
  if (members.length < 2) {
    return { ...view, message: 'A merge needs at least two rules; mark them with space.' }
  }
  return {
    ...view,
    mode: 'mergeRetain',
    form: { ...blankForm('merge'), members: [...members], choice: Math.max(0, members.indexOf(retainId)), scopes: scopeChoices(inventory), scope: prefill },
  }
}

/** Prefills the new rule: the excerpt, the observation's repository when it has one, its suggested surfaces. */
function startCreate(view: ViewState, inventory: Inventory, observationId: string): ViewState {
  const observation = observationById(inventory, observationId)
  if (!observation) {
    return { ...view, message: 'This observation is gone; press r to reload.' }
  }
  const scopes: Scope[] = [{ kind: 'global', repoKey: '' }]
  if (observation.repo_key) {
    scopes.push({ kind: 'repository', repoKey: observation.repo_key })
  }
  return {
    ...view,
    mode: 'newRuleDirective',
    draft: observation.excerpt,
    form: {
      ...blankForm('create'),
      observationId,
      scopes,
      choice: scopes.length - 1,
      options: [...inventory.surfaces],
      checked: sortedUnique(observation.suggested_surfaces),
    },
  }
}

// ── Helpers ─────────────────────────────────────────────────────────────

/** Every surface some rule has, sorted. */
const surfacesInUse = (inventory: Inventory) => sortedUnique(inventory.rules.flatMap(rule => rule.surfaces))

function movedCursor(cursor: number, count: number, key: string): number {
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

const clamped = (cursor: number, count: number) => Math.max(0, Math.min(cursor, count - 1))

const nextOption = (options: string[], current: string) => options[(options.indexOf(current) + 1) % options.length]!

const scopeIndex = (scopes: Scope[], target: Scope) => Math.max(0, scopes.findIndex(scope => sameScope(scope, target)))

/** A sorted copy of values with value added or removed. */
const toggled = (values: string[], value: string) => (values.includes(value) ? values.filter(one => one !== value) : sortedUnique([...values, value]))
