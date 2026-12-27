// The inventory is the JSON `hunkyard preferences list --json` prints
// (internal/preferences/curation_inventory.go), keys exactly as given.
// A key the engine omits when empty is optional here.

export type InventoryRule = {
  id: string
  directive: string
  status: string
  origin: string
  scope_kind: 'global' | 'repository'
  repo_key?: string
  surfaces: string[]
  is_pinned: boolean
  is_accepted: boolean
  is_editable: boolean
  pack?: string
  pack_key?: string
  pack_title?: string
  is_muted: boolean
  layer: string
  not_delivered?: string
  graded?: RuleGrades
  observations: number
  sessions: number
  repositories: number
  explicit: number
  examples: string[]
  example?: RuleExample
  conflicts_with: string[]
  superseded_by?: string
  guard_ids: string[]
  created_at: string
  updated_at: string
}

export type RuleGrades = {
  useful: number
  not_useful: number
  ignored: number
  /** Graded edits that held the rule in context and followed it. */
  followed?: number
  ranks?: { language: string; score: number }[]
}

export type InventoryPack = {
  name: string
  title?: string
  emoji?: string
  version?: string
  rules: number
  muted: number
  disabled: boolean
  source?: string
  reach?: string[]
  delivered: number
  tokens: number
  displaced: number
}

export type RuleExample = { prefer: string; avoid: string }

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
  key: string
  rule_ids: string[]
  observation_id?: string
  retain_id?: string
  scope_kind?: 'global' | 'repository'
  repo_key?: string
  reason: string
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
  surfaces: string[]
  core_load: CoreLoad[]
  packs: InventoryPack[]
}

export type Tab = 'suggestions' | 'rules' | 'packs'

export type StatusFilter = 'live' | 'candidate' | 'active' | 'core' | 'retired' | 'all'

export type ComplianceFilter = 'all' | 'needs attention' | 'followed' | 'ungraded'

export type Mode =
  | 'browse'
  | 'menu'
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
  | 'exampleChoice'
  | 'examplePrefer'
  | 'exampleAvoid'
  | 'help'

export type Scope = { kind: 'global' | 'repository'; repoKey: string }

export type FormKind = 'search' | 'edit' | 'surfaces' | 'rescope' | 'retire' | 'merge' | 'create' | 'example'

export type Form = {
  kind: FormKind
  ruleId: string
  observationId: string
  members: string[]
  retainedId: string
  scopes: Scope[]
  options: string[]
  checked: string[]
  choice: number
  directive: string
  scope: Scope | null
  fromMarks: boolean
  exampleDraft: RuleExample
  batch: string[]
}

export type BatchItem = { id: string; op: CommandOp }

export type BatchRun = {
  doing: string
  done: string
  items: BatchItem[]
  current: string
  total: number
  skipped: number
  applied: number
  refused: number
  refusal: string
  handled: string[]
  stopping: boolean
}

export type ViewState = {
  tab: Tab
  suggestionCursor: number
  ruleCursor: number
  packCursor: number
  member: number
  statusFilter: StatusFilter
  scopeFilter: string
  surfaceFilter: string
  packFilter: string
  layerFilter: string
  search: string
  /** The compliance filter: all | needs attention | followed | ungraded. */
  complianceFilter: ComplianceFilter
  /** Sort each scope's rules by how often grading found them useful. */
  byUseful: boolean
  marks: Record<Tab, string[]>
  range: { anchor: number; base: string[] } | null
  batch: BatchRun | null
  mode: Mode
  menuCursor: number
  draft: string
  form: Form | null
  message: string
}

export type ExampleChange = { example?: RuleExample; noExample?: boolean }

export type Op =
  | { type: 'accept' | 'pin' | 'unpin' | 'retire' | 'restore' | 'resolve' | 'ignore'; id: string }
  | ({ type: 'edit'; id: string; directive?: string; surfaces?: string[] } & ExampleChange)
  | { type: 'rescope'; id: string; scope: 'global' | 'repository'; repoKey?: string }
  | ({ type: 'merge'; into: string; from: string[]; directive?: string; scope?: 'global' | 'repository'; repoKey?: string } & ExampleChange)
  | { type: 'separate'; ids: string[] }
  | { type: 'create'; from?: string; directive: string; scope: 'global' | 'repository'; repoKey?: string; surfaces: string[]; example?: RuleExample }
  | { type: 'mute' | 'unmute'; pack: string; id: string }
  | { type: 'enable' | 'disable'; pack: string }
  | { type: 'ask'; keys: string[] }
  | { type: 'polish'; scope: string }
  | { type: 'reload' }

export type CommandOp = Exclude<Op, { type: 'ask' | 'polish' | 'reload' }>

/**
 * Any other string of two or more characters is pasted text: a text field takes
 * it, every other mode ignores it, so pasted text never runs as commands.
 */
export type KeyName =
  | 'up'
  | 'down'
  | 'left'
  | 'right'
  | 'pgup'
  | 'pgdn'
  | 'home'
  | 'end'
  | 'enter'
  | 'esc'
  | 'backspace'
  | 'tab'
  | 'shift+up'
  | 'shift+down'
  | 'shift+pgup'
  | 'shift+pgdn'
  | 'shift+home'
  | 'shift+end'

export type Line = {
  text: string
  tone?: 'cursor' | 'dim'
  /** The text's colour, a theme key or a raw colour. */
  color?: string
  /** The row's background, behind every span. */
  background?: string
  /** The text in runs of their own colour; joined, they are text. */
  spans?: Span[]
}

/** A run of a line's text drawn in its own colour, dimmed or bold. */
export type Span = { text: string; color?: string; dim?: boolean; bold?: boolean }

export type Click =
  | { kind: 'key'; key: string }
  | { kind: 'row' | 'member' | 'menu' | 'choice' | 'mark'; index: number }
  | { kind: 'header' }

export type Region = { row: number; from: number; to: number; click: Click }

export type Frame = { lines: Line[]; regions: Region[] }

export type InputEntry = { seq: number; key: string } | { seq: number; click: { x: number; y: number } }

export type YardProps = {
  lines: Line[]
  escapeButton: 'stop' | 'cancel' | 'close' | 'clear marks' | null
  ackSeq: number
}

export type Job = 'maintenance' | 'polish'

/** When one job runs next (internal/preferences/schedule.go jobTiming). */
export type JobTiming = {
  state: 'off' | 'idle' | 'due' | 'scheduled' | 'running'
  next: string
  at?: string
  failed?: string
}

export type Schedule = { pending: number; maintenance: JobTiming; polish: JobTiming }

export type RunNow = { job: Job; at: number; isSeen: boolean }

declare module 'claude-code' {
  interface PluginState {
    'hunkyard-yard': {
      inventory: Inventory
      /** Tagged: a view stored by an older version reads as the initial one. */
      view: Shaped<ViewState>
      isOpen: boolean
      error: string | null
      keySeq: number
      schedule: Schedule | null
      runNow: RunNow | null
    }
  }
}
