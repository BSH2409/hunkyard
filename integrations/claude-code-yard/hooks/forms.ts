// The forms: how each one opens, the keys of its steps, and the operation
// its last step decides. Mirrors internal/yardtui/forms.go.

import type { Form, FormKind, Inventory, InventoryRule, Mode, Op, Scope, ViewState } from '../types'
import { rescopeBatch, retireBatch } from './batch'
import { marksOf } from './marks'
import {
  DIRECTIVE_LIMIT,
  EXAMPLE_LIMIT,
  EXAMPLE_MODES,
  SURFACE_MODES,
  TEXT_MODES,
  choiceCount,
  draftLength,
  observationById,
  movedCursor,
  ruleById,
  sameScope,
  scopeChoices,
  scopeOf,
  selectedRule,
  sortedUnique,
  toggled,
} from './selection'

export type Result = { view: ViewState; op: Op | null }

export const none = (view: ViewState): Result => ({ view, op: null })

/** The answers of a confirmation, in the order the chooser lists them. */
const CONFIRM_YES = 0
export const CONFIRM_NO = 1

export const GONE_RULE = 'This rule is gone; press r to reload.'

/** Keys with a name; any other key of two or more characters is pasted text. */
export const NAMED_KEYS = new Set([
  'up',
  'down',
  'left',
  'right',
  'pgup',
  'pgdn',
  'home',
  'end',
  'enter',
  'esc',
  'backspace',
  'tab',
  'shift+up',
  'shift+down',
  'shift+pgup',
  'shift+pgdn',
  'shift+home',
  'shift+end',
])

const DECLINED: Partial<Record<FormKind, string>> = {
  retire: 'Rule not retired.',
  merge: 'Rules not merged.',
  create: 'Rule not created.',
}

export function blankForm(kind: FormKind): Form {
  return {
    kind,
    ruleId: '',
    observationId: '',
    members: [],
    retainedId: '',
    scopes: [],
    options: [],
    checked: [],
    choice: 0,
    directive: '',
    scope: null,
    fromMarks: false,
    exampleDraft: { prefer: '', avoid: '' },
    batch: [],
  }
}

const closed = (view: ViewState): ViewState => ({ ...view, mode: 'browse', form: null, draft: '' })

const finished = (view: ViewState, op: Op): Result => ({ view: closed(view), op })

/** Applies key to the open form. */
export function reduceForm(view: ViewState, inventory: Inventory, key: string): Result {
  const form = view.form
  if (!form || key === 'esc') {
    return none(closed(view))
  }
  if (TEXT_MODES.has(view.mode)) {
    return reduceEditor(view, inventory, key)
  }
  if (view.mode === 'confirm') {
    const declined = none({ ...closed(view), message: form.batch.length > 0 ? 'Rules not retired.' : (DECLINED[form.kind] ?? '') })
    if (key === 'y') return advance(view, inventory, form)
    if (key === 'n') return declined
    if (key === 'enter') return form.choice === CONFIRM_YES ? advance(view, inventory, form) : declined
  } else if (key === 'enter') {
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
  if (EXAMPLE_MODES.has(view.mode)) {
    const side = view.mode === 'examplePrefer' ? 'prefer' : 'avoid'
    if (directive === '') return none({ ...view, message: `The ${side} side cannot be empty.` })
    if (draftLength(view.draft) > EXAMPLE_LIMIT) return none({ ...view, message: `The ${side} side can be at most ${EXAMPLE_LIMIT} characters.` })
  } else if (TEXT_MODES.has(view.mode) && view.mode !== 'search') {
    if (directive === '') return none({ ...view, message: 'A directive cannot be empty.' })
    // The engine refuses a longer directive everywhere but a rule added by
    // hand, so the form refuses it for all of them.
    if (draftLength(view.draft) > DIRECTIVE_LIMIT) return none({ ...view, message: `A directive can be at most ${DIRECTIVE_LIMIT} characters.` })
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
      if (form.batch.length > 0) return none(rescopeBatch(view, inventory, form.batch, chosen))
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
      return next('confirm', { scope: form.scopes[form.choice]!, choice: CONFIRM_NO })
    case 'newRuleDirective':
      return next('newRuleScope', { directive })
    case 'newRuleScope':
      return next('newRuleSurfaces', { scope: form.scopes[form.choice]!, choice: 0 })
    case 'newRuleSurfaces':
      return next('confirm', { choice: CONFIRM_NO })
    case 'exampleChoice':
      if (form.choice === EXAMPLE_REMOVE) return finished(view, { type: 'edit', id: form.ruleId, noExample: true })
      return none({ ...view, mode: 'examplePrefer', draft: form.exampleDraft.prefer })
    case 'examplePrefer':
      return none({ ...view, mode: 'exampleAvoid', form: { ...form, exampleDraft: { ...form.exampleDraft, prefer: directive } }, draft: form.exampleDraft.avoid })
    case 'exampleAvoid':
      return finished(view, { type: 'edit', id: form.ruleId, example: { prefer: form.exampleDraft.prefer, avoid: directive } })
  }

  switch (form.kind) {
    case 'retire':
      if (form.batch.length > 0) return none(retireBatch(view, inventory, form.batch))
      return finished(view, { type: 'retire', id: form.ruleId })
    case 'merge':
      return finished(form.fromMarks ? { ...view, marks: { ...view.marks, rules: [] } } : view, mergeOp(inventory, form))
  }
  const scope = form.scope ?? { kind: 'global', repoKey: '' }
  const from = form.observationId === '' ? {} : { from: form.observationId }
  return finished(view, { type: 'create', ...from, directive: form.directive, scope: scope.kind, ...repoKeyOf(scope), surfaces: [...form.checked] })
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

// ── Opening a form ──────────────────────────────────────────────────────

/** The example choice's Remove row. */
const EXAMPLE_REMOVE = 1

/** E: the prefer step prefilled from the rule's example, after a choice between changing and removing it when the rule has one. */
export function startExample(view: ViewState, rule: InventoryRule): ViewState {
  const exampleDraft = rule.example ? { ...rule.example } : { prefer: '', avoid: '' }
  return {
    ...view,
    mode: rule.example ? 'exampleChoice' : 'examplePrefer',
    draft: exampleDraft.prefer,
    form: { ...blankForm('example'), ruleId: rule.id, exampleDraft },
  }
}

/** m on marked rules: the merge form over the marked rules it can merge; the merge clears the marks. */
export function startMarkedMerge(view: ViewState, inventory: Inventory, members: string[]): ViewState {
  const marked = marksOf(view).length
  if (members.length === 1 && marked > 1) {
    return { ...view, message: `Only 1 of the ${marked} marked can be merged; pack rules and retired rules cannot.` }
  }
  const started = startMerge(view, inventory, members, '', null)
  return started.form ? { ...started, form: { ...started.form, fromMarks: true } } : started
}

/** Opens the merge form with retainId chosen; a null prefill scope means the retained rule's. */
export function startMerge(view: ViewState, inventory: Inventory, members: string[], retainId: string, prefill: Scope | null): ViewState {
  if (members.length < 2) {
    return { ...view, message: MERGE_NEEDS_TWO }
  }
  return {
    ...view,
    mode: 'mergeRetain',
    form: { ...blankForm('merge'), members: [...members], choice: Math.max(0, members.indexOf(retainId)), scopes: scopeChoices(inventory), scope: prefill },
  }
}

/** x on marks: one Yes / No for every rule of ids. */
export const startRetireBatch = (view: ViewState, ids: string[]): ViewState => ({
  ...view,
  mode: 'confirm',
  form: { ...blankForm('retire'), choice: CONFIRM_NO, batch: ids },
})

/** g on marked rules: one scope chooser for every rule of ids, on the selected rule's scope. */
export function startRescopeBatch(view: ViewState, inventory: Inventory, ids: string[]): ViewState {
  const scopes = scopeChoices(inventory)
  const selected = selectedRule(inventory, view)
  return { ...view, mode: 'rescope', form: { ...blankForm('rescope'), scopes, choice: selected ? scopeIndex(scopes, scopeOf(selected)) : 0, batch: ids } }
}

export const MERGE_NEEDS_TWO = 'A merge needs at least two rules; mark them with space.'

/**
 * Opens the new rule form. From an observation it prefills the excerpt, the
 * observation's repository when it has one, and its suggested surfaces.
 * Without one (observationId '') it starts empty, offers every scope and
 * preselects the one the scope filter shows, or global.
 */
export function startCreate(view: ViewState, inventory: Inventory, observationId: string): ViewState {
  if (observationId === '') {
    const scopes = scopeChoices(inventory)
    const filtered: Scope = view.scopeFilter === 'global' ? { kind: 'global', repoKey: '' } : { kind: 'repository', repoKey: view.scopeFilter }
    return {
      ...view,
      mode: 'newRuleDirective',
      draft: '',
      form: { ...blankForm('create'), scopes, choice: scopeIndex(scopes, filtered), options: [...inventory.surfaces] },
    }
  }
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

export const scopeIndex = (scopes: Scope[], target: Scope) => Math.max(0, scopes.findIndex(scope => sameScope(scope, target)))
