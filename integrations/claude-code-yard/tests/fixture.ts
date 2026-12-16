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
  is_muted: false,
  layer: '',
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
    rule('r-imported', 'active', 'global', '', ['security'], { origin: 'team_pack', is_editable: false }),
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
  packs: [],
})

// The Go terminal UI's pack fixture (internal/yardtui/packs_test.go): the
// fixture with r-imported in the Backend pack, a muted Backend rule r-muted
// (shown by the retired filter), every rule's layer, and three packs:
// Backend, on; tidy, off and limited to one directory; milo's own, with no
// source.
/** A global rule in each compliance band, in list order: followed, warn, attention, too few edits, no grades. */
export function gradedFixture(): Inventory {
  const inventory = fixture()
  const grades: (InventoryRule['graded'] | undefined)[] = [
    { useful: 9, not_useful: 0, ignored: 1, followed: 9 },
    { useful: 4, not_useful: 0, ignored: 1, followed: 3 },
    { useful: 1.5, not_useful: 2, ignored: 3, followed: 1 },
    { useful: 0.5, not_useful: 0, ignored: 0, followed: 1 },
    undefined,
  ]
  inventory.rules = ['good', 'warn', 'attention', 'few', 'none'].map((name, at) =>
    rule(`r-${name}`, 'active', 'global', '', ['testing'], grades[at] ? { graded: grades[at] } : {}),
  )
  inventory.suggestions = []
  return inventory
}

export function packFixture(): Inventory {
  const inventory = fixture()
  const layered = inventory.rules.map(one =>
    one.id === 'r-imported'
      ? { ...one, pack: 'shared-backend', pack_title: '🧱 Backend', layer: 'team_pack', not_delivered: 'displaced_by_personal' }
      : { ...one, layer: one.scope_kind },
  )
  const muted = rule('r-muted', 'superseded', 'global', '', ['api'], {
    origin: 'team_pack',
    is_editable: false,
    is_muted: true,
    pack: 'shared-backend',
    pack_title: '🧱 Backend',
    layer: 'team_pack',
    not_delivered: 'muted',
  })
  return {
    ...inventory,
    rules: [...layered, muted],
    packs: [
      { name: 'shared-backend', title: 'Backend', emoji: '🧱', version: '1.2.0', rules: 1, muted: 1, disabled: false, source: 'https://example.test/packs.git', reach: [], delivered: 3, tokens: 45, displaced: 1 },
      { name: 'shared-tidy', version: '0.3.0', rules: 0, muted: 0, disabled: true, source: '/work/packs/tidy', reach: ['/work'], delivered: 0, tokens: 0, displaced: 0 },
      { name: 'repo-milo-0123456789ab', rules: 2, muted: 0, disabled: false, reach: [], delivered: 0, tokens: 0, displaced: 0 },
    ],
  }
}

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
