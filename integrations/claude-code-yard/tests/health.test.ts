import { describe, expect, test } from 'claude-code/testing'

import { linesOf, visibleRules } from '../hooks/model'
import { cellWidth } from '../hooks/text'
import type { Inventory, Line } from '../types'
import { fixture, gradedFixture, keys, press, shown } from './fixture'

const draw = (inventory: Inventory, sequence: string[], columns = 60, rows = 30) => linesOf(press(inventory, sequence).view, inventory, columns, rows)

const rowOf = (lines: Line[], id: string) => lines.find(line => line.text.includes(`Directive of ${id}`) && line.text.includes('active '))!

describe('rules coloured by status, usefulness and compliance', () => {
  test('a row carries its status colour, a usefulness bar, and a tint only when edits often break the rule', () => {
    const lines = draw(gradedFixture(), keys('2 end'))
    const cases: [string, string, string | undefined][] = [
      ['r-good', '▮▮▮▮▮', undefined],
      ['r-warn', '▮▮▯▯▯', '#3a321c'],
      ['r-attention', '▮▯▯▯▯', 'diffRemovedDimmed'],
      ['r-few', '▮▯▯▯▯', undefined],
    ]
    for (const [id, bar, background] of cases) {
      const row = rowOf(lines, id)
      expect(row.text).toContain(`active     ${bar} Directive of ${id}`)
      expect(row.background).toBe(background)
      expect(row.text).not.toContain('%')
      expect(row.spans!.map(span => span.text).join('')).toBe(row.text)
      expect(row.spans!.find(span => span.text === 'active')!.color).toBe('success')
      expect(row.spans!.find(span => span.text === bar)!.color).toBe('suggestion')
    }
    const selected = rowOf(lines, 'r-none')
    expect(selected.tone).toBe('cursor')
    expect(selected.spans!.find(span => span.text === '▯▯▯▯▯')!.dim).toBe(true)
    const onAttention = rowOf(draw(gradedFixture(), keys('2 j j')), 'r-attention')
    expect(onAttention.tone).toBe('cursor')
    expect(onAttention.background).toBeUndefined()
  })

  test('each status has its colour, and a retired rule its directive dim', () => {
    const lines = draw(fixture(), keys('2 t t t t t'), 60, 40)
    const statusSpan = (status: string) => lines.flatMap(line => line.spans ?? []).find(span => span.text === status)!
    expect(statusSpan('core')).toEqual({ text: 'core', color: 'merged', bold: true })
    expect(statusSpan('candidate').color).toBe('warning')
    expect(statusSpan('dormant')).toEqual({ text: 'dormant', color: 'warning', dim: true })
    expect(statusSpan('conflicted').color).toBe('error')
    expect(statusSpan('retired').dim).toBe(true)
    const retired = lines.find(line => line.text.includes('Directive of r-retired'))!
    expect(retired.spans!.find(span => span.text.startsWith('Directive'))!.dim).toBe(true)
  })

  test("the detail shows compliance, coloured when it is low, and the rows never show it", () => {
    const cases: [string, string[], string | undefined][] = [
      ['', ['followed  90% · 9 of 10 graded edits', 'ignored   1 edit broke it while it was in context', 'useful    ▮▮▮▮▮ 9 times'], undefined],
      ['j', ['followed  75% · 3 of 4 graded edits', 'next      Reword it'], 'warning'],
      ['j j', ['followed  25% · 1 of 4 graded edits', 'ignored   3 edits broke it', 'useful    ▮▯▯▯▯ 2 times', 'unhelpful 2 times', 'next      Reword it'], 'error'],
      ['j j j', ['followed  1 edit graded so far, too few to judge', 'useful    ▮▯▯▯▯ 1 time'], undefined],
    ]
    for (const [moves, wants, color] of cases) {
      const lines = draw(gradedFixture(), keys(`2 ${moves}`.trim()), 60, 40)
      const text = shown(lines)
      for (const want of wants) expect(text).toContain(want)
      const followed = lines.find(line => line.text.includes('followed  '))!
      expect(followed.spans?.at(-1)?.color).toBe(color)
    }
    expect(shown(draw(gradedFixture(), keys('2 j j j j'), 60, 40))).not.toContain('followed  ')
  })

  test('C filters by compliance and U sorts each scope by usefulness, both in the header', () => {
    const order = (sequence: string) => {
      const inventory = gradedFixture()
      inventory.rules.reverse()
      return { ids: visibleRules(inventory, press(inventory, keys(sequence)).view).map(rule => rule.id), text: shown(draw(inventory, keys(sequence), 100, 30)) }
    }
    const cases: [string, string[], string][] = [
      ['2 C', ['r-attention', 'r-warn'], 'compliance needs attention'],
      ['2 C C', ['r-good'], 'compliance followed'],
      ['2 C C C', ['r-none', 'r-few'], 'compliance ungraded'],
      ['2 U', ['r-good', 'r-warn', 'r-attention', 'r-few', 'r-none'], 'sort useful'],
    ]
    for (const [sequence, ids, summary] of cases) {
      const { ids: got, text } = order(sequence)
      expect(got).toEqual(ids)
      expect(text).toContain(summary)
    }
    expect(order('2 C C C C').ids).toEqual(['r-none', 'r-few', 'r-attention', 'r-warn', 'r-good'])
    for (const key of ['C', 'U']) {
      const view = press(fixture(), keys(`2 ${key}`)).view
      expect([view.complianceFilter, view.byUseful, view.message]).toEqual(['all', false, 'No rule has been graded yet.'])
    }
  })

  test('cell widths match the terminal Yard for emoji pack titles', () => {
    const cases: [string, number][] = [
      ['♿ Accessibility', 16],
      ['🅰️ Change Detector', 18],
      ['🏛️ Blueprint', 12],
      ['#️⃣ Sharp Edges', 14],
      ['🗄️ Vault', 8],
      ['⚛️ Reconciler', 13],
      ['☕ Bytecode', 11],
      ['🧩 Plugin Whisperer', 19],
      ['📐 OCD', 6],
      ['➕ RAII', 7],
      ['👩‍💻 Dev', 6],
    ]
    for (const [title, width] of cases) expect([title, cellWidth(title)]).toEqual([title, width])
  })
})
