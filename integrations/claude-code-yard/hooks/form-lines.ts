// The open form drawn: its title and step, the text field, the chooser or
// checklist, and the Yes/No chooser of a confirmation, each row a click
// target. Mirrors internal/yardtui/form_view.go.

import type { Form, Inventory, ViewState } from '../types'
import { markedRule, marksOf } from './marks'
import { DIRECTIVE_LIMIT, EXAMPLE_CHOICES, EXAMPLE_LIMIT, EXAMPLE_MODES, SURFACE_MODES, TEXT_MODES, choiceCount, draftLength, ruleById, scopeName } from './selection'
import { type Drawn, clickable, fit, flat, hardWrap, labelled, plain, plural, windowStart, wrap } from './text'

const FORM_TITLES: Record<Form['kind'], string> = {
  search: 'Search rules',
  edit: 'Edit directive',
  surfaces: 'Surfaces',
  rescope: 'Rescope',
  retire: 'Retire rule',
  merge: 'Merge rules',
  create: 'New rule',
  example: 'Example',
}

const STEP_PROMPTS: Partial<Record<ViewState['mode'], string>> = {
  mergeRetain: 'keep which rule?',
  rescope: 'which scope?',
  mergeScope: 'which scope?',
  newRuleScope: 'which scope?',
  surfaces: 'load on which surfaces?',
  newRuleSurfaces: 'load on which surfaces?',
  exampleChoice: 'change or remove?',
  examplePrefer: 'the way the rule asks for',
  exampleAvoid: 'the way the rule replaces',
}

/** The answers in chooser order (CONFIRM_YES, CONFIRM_NO), each with the key it gives. */
const ANSWERS = [
  { label: 'Yes', key: 'y' },
  { label: 'No', key: 'n' },
]

/** The form's title: "Retire 3 marked" for a form over marked items. */
const titleOf = (form: Form) => (form.batch.length > 0 ? `${FORM_TITLES[form.kind].replace(/ rule$/, '')} ${form.batch.length} marked` : FORM_TITLES[form.kind])

/** The open form in rows rows; short of rows it drops the title before the widget. */
export function formLines(view: ViewState, inventory: Inventory, form: Form, width: number, rows: number): Drawn[] {
  const prompt = STEP_PROMPTS[view.mode]
  const head: Drawn[] = [{ text: titleOf(form) + (prompt ? ` · ${prompt}` : '') }, { text: '' }]
  const bodyLength = formBody(view, inventory, form, width, Number.MAX_SAFE_INTEGER).length
  if (rows - head.length < Math.min(bodyLength, 2)) {
    return formBody(view, inventory, form, width, rows)
  }
  return [...head, ...formBody(view, inventory, form, width, rows - head.length)]
}

function formBody(view: ViewState, inventory: Inventory, form: Form, width: number, rows: number): Drawn[] {
  if (TEXT_MODES.has(view.mode)) {
    // A search has no limit; a directive and an example's sides count their characters.
    const [label, limit] =
      view.mode === 'search' ? ['search', 0] : EXAMPLE_MODES.has(view.mode) ? [view.mode === 'examplePrefer' ? 'prefer' : 'avoid', EXAMPLE_LIMIT] : ['directive', DIRECTIVE_LIMIT]
    const field = plain(hardWrap(`${label}: ${view.draft}█`, width))
    const counter = `${draftLength(view.draft)}/${limit}`
    if (limit > 0 && rows > field.length) field.push({ text: ' '.repeat(Math.max(0, width - counter.length)) + counter, tone: 'dim' })
    // Short of rows the field keeps its end, where the cursor is.
    return field.slice(-Math.max(1, rows))
  }
  if (view.mode === 'confirm') {
    const summary = form.batch.length > 0 ? retireBatchSummary(view, inventory, form, width) : confirmSummary(inventory, form, width)
    const answers = ANSWERS.map(({ label, key }, at) => clickable(at === form.choice ? { text: `▸ ${label}`, tone: 'cursor' } : { text: `  ${label}` }, { kind: 'key', key }))
    if (summary.length + 1 + answers.length <= rows) return [...summary, { text: '' }, ...answers]
    return [...summary.slice(0, Math.max(0, rows - answers.length)), ...answers]
  }
  return choiceLines(view, inventory, form, rows)
}

/** Asks once for every marked rule retire fits, counting the marks it skips, and lists their directives a line each. */
function retireBatchSummary(view: ViewState, inventory: Inventory, form: Form, width: number): Drawn[] {
  const marked = marksOf(view).length
  const fits = form.batch.length
  const question = fits < marked ? `Retire ${fits} of the ${marked} marked rules? The others cannot be retired.` : `Retire ${plural(fits, 'marked rule')}?`
  const directives = form.batch.flatMap(id => {
    const rule = markedRule(view, inventory, id)
    return rule ? [{ text: fit(`· ${flat(rule.directive)}`, width) }] : []
  })
  return [...plain(wrap(question, width)), ...directives]
}

function confirmSummary(inventory: Inventory, form: Form, width: number): Drawn[] {
  if (form.kind === 'retire') {
    return [{ text: 'Retire this rule?' }, ...plain(wrap(ruleById(inventory, form.ruleId)?.directive ?? form.ruleId, width))]
  }
  const scope = labelled('scope', form.scope ? scopeName(form.scope) : '', width)
  if (form.kind === 'merge') {
    return [{ text: `Merge ${form.members.length} rules into this one:` }, ...plain(wrap(form.directive, width)), ...scope]
  }
  return [{ text: 'Create this rule:' }, ...plain(wrap(form.directive, width)), ...scope, ...labelled('load', form.checked.join(', '), width)]
}

function choiceLines(view: ViewState, inventory: Inventory, form: Form, rows: number): Drawn[] {
  let texts: string[]
  if (view.mode === 'mergeRetain') {
    texts = form.members.map(id => flat(ruleById(inventory, id)?.directive ?? id))
  } else if (view.mode === 'exampleChoice') {
    texts = [...EXAMPLE_CHOICES]
  } else if (SURFACE_MODES.has(view.mode)) {
    texts = form.options.map(option => (form.checked.includes(option) ? '[x] ' : '[ ] ') + option)
  } else {
    texts = form.scopes.map(scopeName)
  }
  const count = choiceCount(view.mode, form)
  const start = windowStart(form.choice, count, rows)
  return texts
    .slice(start, start + Math.max(1, rows))
    .map((text, at) => clickable(start + at === form.choice ? { text: '▸ ' + text, tone: 'cursor' } : { text: '  ' + text }, { kind: 'choice', index: start + at }))
}
