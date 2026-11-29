// The inventory and key helpers the pure model tests share.

import { initialView, reduceKey } from '../hooks/model'
import type { Inventory, InventoryRule, Op, ViewState } from '../types'

export const REPO_A = 'milo-0123456789ab'
export const REPO_B = 'orion-0123456789ab'

export const SURFACES = ['api', 'architecture', 'communication', 'naming', 'ruby', 'security', 'testing']

export const rule = (id: string, status: string, scope: 'global' | 'repository', repoKey: string, surfaces: string[], over: Partial<InventoryRule> = {}): InventoryRule => ({
  id,
  directive: `Directive of ${id}`,
  status,
  origin: 'user',
  scope_kind: scope,
  ...(repoKey ? { repo_key: repoKey } : {}),
  surfaces,
  is_pinned: false,
  is_accepted: false,
  is_editable: true,
  observations: 1,
  sessions: 1,
  repositories: 1,
  explicit: 0,
  examples: [],
  conflicts_with: [],
  guard_ids: [],
  created_at: '2026-10-01T00:00:00Z',
  updated_at: '2026-10-01T00:00:00Z',
  ...over,
})

// The Go terminal UI's fixture (internal/yardtui/model_test.go). The live
// filter shows the global rules first, r-cand, r-dormant, r-active, r-core,
// r-conf1, r-conf2, r-imported, then r-dup1 (milo) and r-dup2 (orion); the
// retired filter shows r-retired, r-merged.
export const fixture = (): Inventory => ({
  generation_id: 'g-1',
  rules: [
    rule('r-cand', 'candidate', 'global', '', ['communication']),
    rule('r-dormant', 'dormant', 'global', '', ['naming']),
    rule('r-active', 'active', 'global', '', ['architecture']),
    rule('r-core', 'core', 'global', '', ['communication'], { is_pinned: true }),
    rule('r-conf1', 'conflicted', 'global', '', ['testing'], { conflicts_with: ['r-conf2'] }),
    rule('r-conf2', 'conflicted', 'global', '', ['testing'], { conflicts_with: ['r-conf1'] }),
    rule('r-imported', 'active', 'global', '', ['security'], { origin: 'source_pack', is_editable: false }),
    rule('r-dup1', 'active', 'repository', REPO_A, ['testing'], { observations: 3, sessions: 2, explicit: 1 }),
    rule('r-dup2', 'candidate', 'repository', REPO_B, ['testing']),
    rule('r-retired', 'superseded', 'global', '', ['naming']),
    rule('r-merged', 'superseded', 'global', '', [], { superseded_by: 'r-active' }),
  ],
  observations: [
    { id: 'obs-1', source: 'claude', repo_key: REPO_A, excerpt: 'tabs', suggested_surfaces: ['ruby'], captured_at: '2026-10-02T00:00:00Z' },
  ],
  suggestions: [
    { kind: 'conflict', key: 'conflict:1', rule_ids: ['r-conf1', 'r-conf2'], reason: 'These 2 rules conflict: keep one of them.' },
    {
      kind: 'duplicate',
      key: 'duplicate:1',
      rule_ids: ['r-dup1', 'r-dup2'],
      retain_id: 'r-dup2',
      scope_kind: 'global',
      reason: 'These 2 rules have similar directives: merge them or keep them separate.',
    },
    { kind: 'observation', key: 'observation:1', rule_ids: [], observation_id: 'obs-1', reason: 'A captured observation is waiting.' },
    { kind: 'stale_candidate', key: 'stale_candidate:1', rule_ids: ['r-cand'], reason: 'Untouched for 31 days.', age_days: 31 },
  ],
  repositories: [REPO_A, REPO_B],
  surfaces: SURFACES,
  core_load: [{ scope_kind: 'global', rules: 1, estimated_tokens: 12, budget_tokens: 600 }],
})

export const LIVE = ['r-cand', 'r-dormant', 'r-active', 'r-core', 'r-conf1', 'r-conf2', 'r-imported', 'r-dup1', 'r-dup2']

/** Whitespace-separated tokens: `space` is the space key, every other token is one key. */
export const keys = (tokens: string): string[] =>
  tokens
    .split(/\s+/)
    .filter(Boolean)
    .map(token => (token === 'space' ? ' ' : token))

/** Text typed one key at a time. */
export const typed = (text: string): string[] => [...text]

export function press(inventory: Inventory, sequence: string[], start: ViewState = initialView()): { view: ViewState; op: Op | null } {
  let view = start
  let op: Op | null = null
  for (const key of sequence) {
    ;({ view, op } = reduceKey(view, inventory, key))
  }
  return { view, op }
}

/** The pane's lines as one text. */
export const shown = (lines: { text: string }[]) => lines.map(line => line.text).join('\n')
