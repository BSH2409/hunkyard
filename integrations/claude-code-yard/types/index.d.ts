// The inventory is the JSON `hunkyard preferences list --json` prints
// (internal/preferences/curation_inventory.go), keys exactly as given.
// A key the engine omits when empty is optional here.

export type InventoryRule = {
  id: string
  directive: string
  /** candidate | dormant | active | core | conflicted | superseded */
  status: string
  /** user, or source_pack / team_pack for an imported rule */
  origin: string
  scope_kind: 'global' | 'repository'
  repo_key?: string
  surfaces: string[]
  is_pinned: boolean
  is_accepted: boolean
  /** False for an imported rule, which is read-only. */
  is_editable: boolean
  observations: number
  sessions: number
  repositories: number
  explicit: number
  examples: string[]
  conflicts_with: string[]
  /** Set on a rule merged into another; a rule the user retired has none. */
  superseded_by?: string
  guard_ids: string[]
  created_at: string
  updated_at: string
}

export type InventoryObservation = {
  id: string
  source: string
  repo_key?: string
  excerpt: string
  suggested_surfaces: string[]
  captured_at: string
}

export type Suggestion = {
  kind: 'conflict' | 'duplicate' | 'observation' | 'stale_candidate'
  /** Stable across reloads: the kind and a digest of the IDs. */
  key: string
  rule_ids: string[]
  observation_id?: string
  /** duplicate: the rule the engine proposes to keep. */
  retain_id?: string
  /** duplicate: the scope the engine proposes for the merged rule. */
  scope_kind?: 'global' | 'repository'
  repo_key?: string
  reason: string
  /** stale_candidate: days since the rule last changed. */
  age_days?: number
}

export type CoreLoad = {
  scope_kind: 'global' | 'repository'
  repo_key?: string
  rules: number
  estimated_tokens: number
  budget_tokens: number
}

export type Inventory = {
  generation_id: string
  rules: InventoryRule[]
  observations: InventoryObservation[]
  suggestions: Suggestion[]
  repositories: string[]
  /** The engine's canonical surfaces, offered by every surfaces checklist. */
  surfaces: string[]
  core_load: CoreLoad[]
}

export type Tab = 'inbox' | 'rules'

export type StatusFilter = 'live' | 'candidate' | 'active' | 'core' | 'retired' | 'all'

/**
 * What the keys drive now: the list, the help screen, or one step of a
 * form. `confirm` is the y/n step of a retire, merge or create.
 */
export type Mode =
  | 'browse'
  | 'search'
  | 'editDirective'
  | 'surfaces'
  | 'rescope'
  | 'mergeRetain'
  | 'mergeDirective'
  | 'mergeScope'
  | 'confirm'
  | 'newRuleDirective'
  | 'newRuleScope'
  | 'newRuleSurfaces'
  | 'help'

/** A scope choice; repoKey is '' for global. */
export type Scope = { kind: 'global' | 'repository'; repoKey: string }

export type FormKind = 'search' | 'edit' | 'surfaces' | 'rescope' | 'retire' | 'merge' | 'create'

/** The open form. Fields a kind does not use keep their empty value. */
export type Form = {
  kind: FormKind
  /** edit, surfaces, rescope, retire: the rule being changed. */
  ruleId: string
  /** create: the observation the rule is made from. */
  observationId: string
  /** merge: the rules being merged. */
  members: string[]
  /** merge: the rule kept, once chosen. */
  retainedId: string
  /** The scope chooser's options. */
  scopes: Scope[]
  /** The surfaces checklist's options. */
  options: string[]
  /** The surfaces checklist's checked options, sorted. */
  checked: string[]
  /** Cursor of the retained, scope and surfaces choosers. */
  choice: number
  /** merge, create: the directive, once confirmed. */
  directive: string
  /** merge: the suggestion's scope until one is chosen (null: the retained rule's); create: the chosen scope. */
  scope: Scope | null
  /** A merge of marked rules clears the marks. */
  fromMarks: boolean
}

export type ViewState = {
  tab: Tab
  /** Index into inventory.suggestions. */
  inboxCursor: number
  /** Index into the rules the filters show. */
  ruleCursor: number
  /** The selected member of the conflict under inboxCursor. */
  member: number
  statusFilter: StatusFilter
  /** '' for every scope, 'global', or a repository key. */
  scopeFilter: string
  /** '' for every surface, or one surface. */
  surfaceFilter: string
  search: string
  /** Sorted IDs of the rules marked for a merge. */
  marked: string[]
  mode: Mode
  /** The text field of a search, edit, merge or create form. */
  draft: string
  form: Form | null
  /** The footer sentence: a refusal, a result, or what a key did not do. */
  message: string
}

/** A decision the model made; the pane runs it as a `hunkyard preferences` command. */
export type Op =
  | { type: 'accept' | 'pin' | 'unpin' | 'retire' | 'restore' | 'resolve' | 'ignore'; id: string }
  | { type: 'edit'; id: string; directive?: string; surfaces?: string[] }
  | { type: 'rescope'; id: string; scope: 'global' | 'repository'; repoKey?: string }
  | { type: 'merge'; into: string; from: string[]; directive?: string; scope?: 'global' | 'repository'; repoKey?: string }
  | { type: 'separate'; ids: string[] }
  | { type: 'create'; from: string; directive: string; scope: 'global' | 'repository'; repoKey?: string; surfaces: string[] }
  | { type: 'ask'; key: string }
  | { type: 'reload' }

/**
 * A key as `reduceKey` takes it, the names the Go terminal UI uses:
 * a printable key is its one character (`'j'`, `'A'`, `' '` for space);
 * the others are named. Any other string of two or more characters is
 * pasted text: a text field takes it, every other mode ignores it, so
 * pasted text never runs as commands.
 */
export type KeyName =
  | 'up'
  | 'down'
  | 'pgup'
  | 'pgdn'
  | 'home'
  | 'end'
  | 'enter'
  | 'esc'
  | 'backspace'
  | 'tab'

/** One drawn line. `cursor` is the selected row, `dim` is chrome and hints. */
export type Line = { text: string; tone?: 'cursor' | 'dim' }

/** One key the pane's client posted, numbered so a repeat is recognised. */
export type KeyEntry = { seq: number; key: string }

/** What the hooks module hands the pane's client. */
export type YardProps = {
  lines: Line[]
  /** An open form shows a cancel button. */
  canCancel: boolean
  /** The highest key sequence number received; the client drops entries up to it. */
  ackSeq: number
}

declare module 'claude-code' {
  interface PluginState {
    'hunkyard-yard': {
      inventory: Inventory
      view: ViewState
      isOpen: boolean
      /** Why the inventory could not be read (a missing binary, a failed list), or null. */
      error: string | null
      /** The highest key sequence number received from the client; 0 before the first. */
      keySeq: number
    }
  }
}
