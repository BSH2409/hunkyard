// The inventory is the JSON `hunkyard preferences list --json` prints
// (internal/preferences/curation_inventory.go), keys exactly as given.
// A key the engine omits when empty is optional here.

export type InventoryRule = {
  id: string
  directive: string
  /** candidate | dormant | active | core | conflicted | superseded */
  status: string
  /** user, or team_pack for an imported rule */
  origin: string
  scope_kind: 'global' | 'repository'
  repo_key?: string
  surfaces: string[]
  is_pinned: boolean
  is_accepted: boolean
  /** False for an imported rule, which is read-only. */
  is_editable: boolean
  /** The pack an imported rule belongs to, its key there, and the pack's emoji and display name. */
  pack?: string
  pack_key?: string
  pack_title?: string
  /** A pack rule the user turned off. */
  is_muted: boolean
  /** The selection layer the rule ranks in: repository | repository_pack | global | team_pack. */
  layer: string
  /**
   * Why a pack rule does not reach sessions in the repository the list was
   * read in: muted | pack_not_active_here | displaced_by_personal; absent
   * when it does.
   */
  not_delivered?: string
  /** What graded edits say about a pack rule. */
  graded?: RuleGrades
  observations: number
  sessions: number
  repositories: number
  explicit: number
  /** What the developer said: evidence for the rule, not its example. */
  examples: string[]
  /** The rule's example, which agents read under the directive; absent when it has none. */
  example?: RuleExample
  conflicts_with: string[]
  /** Set on a rule merged into another; a rule the user retired has none. */
  superseded_by?: string
  guard_ids: string[]
  created_at: string
  updated_at: string
}

/** A rule's graded evidence summed over every kind of file. */
export type RuleGrades = {
  useful: number
  not_useful: number
  ignored: number
  /** Graded edits that held the rule in context and followed it. */
  followed?: number
  ranks?: { language: string; score: number }[]
}

/** One installed pack. */
export type InventoryPack = {
  name: string
  title?: string
  emoji?: string
  version?: string
  rules: number
  muted: number
  disabled: boolean
  /** Where it was installed from; absent for a pack imported from a folder or a repository's own. */
  source?: string
  /** The directories and remote patterns it is limited to; absent: every repository. */
  reach?: string[]
  /** Its rules sessions received in the last week, one per rule and session, and their estimated tokens. */
  delivered: number
  tokens: number
  /** Its rules a personal rule hides in this repository. */
  displaced: number
}

/** A rule's example: one line that follows the rule and one it replaces. */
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
  packs: InventoryPack[]
}

export type Tab = 'suggestions' | 'rules' | 'packs'

export type StatusFilter = 'live' | 'candidate' | 'active' | 'core' | 'retired' | 'all'

export type ComplianceFilter = 'all' | 'needs attention' | 'followed' | 'ungraded'

/**
 * What the keys drive now: the list, the actions menu, the help screen, or
 * one step of a form. `confirm` is the Yes/No step of a retire, merge or
 * create.
 */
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

/** A scope choice; repoKey is '' for global. */
export type Scope = { kind: 'global' | 'repository'; repoKey: string }

export type FormKind = 'search' | 'edit' | 'surfaces' | 'rescope' | 'retire' | 'merge' | 'create' | 'example'

/** The open form. Fields a kind does not use keep their empty value. */
export type Form = {
  kind: FormKind
  /** edit, surfaces, rescope, retire: the rule being changed. */
  ruleId: string
  /** create: the observation the rule is made from; '' for a rule added by hand. */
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
  /** Cursor of the retained, scope and surfaces choosers, and of the confirmation: 0 Yes, 1 No. */
  choice: number
  /** merge, create: the directive, once confirmed. */
  directive: string
  /** merge: the suggestion's scope until one is chosen (null: the retained rule's); create: the chosen scope. */
  scope: Scope | null
  /** A merge of marked rules clears the marks. */
  fromMarks: boolean
  /** example: prefills the prefer and avoid steps and holds the prefer side once confirmed. */
  exampleDraft: RuleExample
  /** retire, rescope: the marked items the form is for; [] for one rule. */
  batch: string[]
}

/** One marked item of a batch and the command that handles it. */
export type BatchItem = { id: string; op: CommandOp }

/** A batch under way: the items not yet run, and how the ones run went. */
export type BatchRun = {
  /** The footer while an item runs, as "Retiring %d of %d…". */
  doing: string
  /** The closing sentence's start, as "Retired %d". */
  done: string
  items: BatchItem[]
  /** The item running. */
  current: string
  total: number
  /** The marks the action does not fit. */
  skipped: number
  applied: number
  refused: number
  /** The first refusal's sentence. */
  refusal: string
  /** The items applied, whose marks go when the batch ends. */
  handled: string[]
  /** Escape was pressed: stop after the item running. */
  stopping: boolean
}

export type ViewState = {
  tab: Tab
  /** Index into inventory.suggestions. */
  suggestionCursor: number
  /** Index into the rules the filters show, grouped by scope; group headers are not counted. */
  ruleCursor: number
  /** Index into inventory.packs. */
  packCursor: number
  /** The selected member of the conflict under suggestionCursor. */
  member: number
  statusFilter: StatusFilter
  /** '' for every scope, 'global', or a repository key. */
  scopeFilter: string
  /** '' for every surface, or one surface. */
  surfaceFilter: string
  /** '' for every rule, or a pack's name. */
  packFilter: string
  /** '' for every layer, or one selection layer. */
  layerFilter: string
  search: string
  /** The compliance filter: all | needs attention | followed | ungraded. */
  complianceFilter: ComplianceFilter
  /** Sort each scope's rules by how often grading found them useful. */
  byUseful: boolean
  /** Each tab's marks, sorted: suggestion keys on Suggestions, rule IDs on Rules; the Packs tab marks nothing. */
  marks: Record<Tab, string[]>
  /**
   * A run marked with shift held: the current tab's row where it started and
   * the marks then; null when no run is under way.
   */
  range: { anchor: number; base: string[] } | null
  /** The batch under way, or null. */
  batch: BatchRun | null
  mode: Mode
  /** The selected row of the actions menu while it is open. */
  menuCursor: number
  /** The text field of a search, edit, merge or create form. */
  draft: string
  form: Form | null
  /** The footer sentence: a refusal, a result, or what a key did not do. */
  message: string
}

/** How an edit or merge changes the rule's example: absent keeps it, `example` sets it, `noExample` removes it. */
export type ExampleChange = { example?: RuleExample; noExample?: boolean }

/** A decision the model made; the pane runs it as a `hunkyard preferences` command. */
export type Op =
  | { type: 'accept' | 'pin' | 'unpin' | 'retire' | 'restore' | 'resolve' | 'ignore'; id: string }
  | ({ type: 'edit'; id: string; directive?: string; surfaces?: string[] } & ExampleChange)
  | { type: 'rescope'; id: string; scope: 'global' | 'repository'; repoKey?: string }
  | ({ type: 'merge'; into: string; from: string[]; directive?: string; scope?: 'global' | 'repository'; repoKey?: string } & ExampleChange)
  | { type: 'separate'; ids: string[] }
  /** `from` is the observation the rule is made from; absent for a rule added by hand. */
  | { type: 'create'; from?: string; directive: string; scope: 'global' | 'repository'; repoKey?: string; surfaces: string[]; example?: RuleExample }
  /** Mute or unmute the rule with this ID in pack. */
  | { type: 'mute' | 'unmute'; pack: string; id: string }
  /** Turn an installed pack on or off. */
  | { type: 'enable' | 'disable'; pack: string }
  /** Ask Claude about the suggestions with these keys. */
  | { type: 'ask'; keys: string[] }
  /** Ask Claude to polish the rules of a scope: '' is every scope, 'global', or a repository key. */
  | { type: 'polish'; scope: string }
  | { type: 'reload' }

/** An operation that runs one `hunkyard preferences` command. */
export type CommandOp = Exclude<Op, { type: 'ask' | 'polish' | 'reload' }>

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

/** One drawn line. `cursor` is the selected row, `dim` is chrome and hints. */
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

/**
 * What a click on a region does, as the key or selection it stands for:
 * `key` presses that key (a tab label, a filter in the header, Yes or No);
 * `row` selects that list row, and on the selected row opens the actions
 * menu; `member` selects that member of a conflict; `menu` runs that menu
 * row; `choice` selects that row of a form's chooser (on the selected row,
 * chooses it) or toggles that row of a checklist; `mark` marks or unmarks
 * that list row, from the row's marker column; `header` is a scope's
 * header in the rules list: a click on it does nothing, and the wheel over
 * it moves the selection as over a row.
 */
export type Click =
  | { kind: 'key'; key: string }
  | { kind: 'row' | 'member' | 'menu' | 'choice' | 'mark'; index: number }
  | { kind: 'header' }

/** Cells `from` to `to` (exclusive) of line `row` where a click means `click`. */
export type Region = { row: number; from: number; to: number; click: Click }

/** The pane as laid out once: its lines and where they can be clicked. */
export type Frame = { lines: Line[]; regions: Region[] }

/**
 * One input the pane's client posted, numbered so a repeat is recognised: a
 * key, or a press of the primary button on cell x, y of the lines (0 at the
 * top left). The wheel does not come this way: it reaches the hooks module as
 * the pane's own `ui.scroll`.
 */
export type InputEntry = { seq: number; key: string } | { seq: number; click: { x: number; y: number } }

/** What the hooks module hands the pane's client. */
export type YardProps = {
  lines: Line[]
  /**
   * The label of the button that stands for Escape, which never reaches the
   * pane: `stop` while a batch runs, `cancel` under a form, `close` under the
   * menu or help, `clear marks` while the tab has marks; null when nothing
   * takes Escape.
   */
  escapeButton: 'stop' | 'cancel' | 'close' | 'clear marks' | null
  /** The highest input sequence number received; the client drops entries up to it. */
  ackSeq: number
}

/** An unattended job `hunkyard preferences maintain --auto` runs. */
export type Job = 'maintenance' | 'polish'

/** When one job runs next (internal/preferences/schedule.go jobTiming). */
export type JobTiming = {
  /** off: no maintenance host (or auto polish off); idle: no observation waits; due: the next session start runs it; scheduled: it waits for `at`. */
  state: 'off' | 'idle' | 'due' | 'scheduled' | 'running'
  /** As people read it: off, idle, due now, in 9h, in 3d, running. */
  next: string
  /** RFC3339, while scheduled. */
  at?: string
  /** The error class of the last run, when it failed. */
  failed?: string
}

/** The `schedule` object of `hunkyard preferences status --json`. */
export type Schedule = { pending: number; maintenance: JobTiming; polish: JobTiming }

/** A run started from the band: when (`$.clock.now()`), and whether status has shown it running. */
export type RunNow = { job: Job; at: number; isSeen: boolean }

declare module 'claude-code' {
  interface PluginState {
    'hunkyard-yard': {
      inventory: Inventory
      /** Tagged: a view stored by an older version reads as the initial one. */
      view: Shaped<ViewState>
      isOpen: boolean
      /** Why the inventory could not be read (a missing binary, a failed list), or null. */
      error: string | null
      /** The highest input sequence number received from the client; 0 before the first. */
      keySeq: number
      /** When maintenance and polish run next, as status last read it; null before the first read. */
      schedule: Schedule | null
      /** The run started from the band that has not finished, or null. */
      runNow: RunNow | null
    }
  }
}
