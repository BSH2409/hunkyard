export type Source = 'chat' | 'diff' | 'file'

export type Row = {
  kind: 'title' | 'hunk' | 'line' | 'note'
  text: string
  path?: string
  line?: number
  sign?: '+' | '-' | ' '
  role?: 'user' | 'assistant' | 'tool'
  no?: string
}

export type Doc = { source: Source; title: string; rows: Row[]; error?: string }

export type Reply = {
  id: string
  author: string
  body: string
  at: string
  fromClaude: boolean
}

export type Thread = {
  id: string
  kind: 'chat' | 'code'
  path: string
  start: number
  end: number
  quote: string
  body: string
  author: string
  fromClaude: boolean
  at: string
  resolved: boolean
  replies: Reply[]
}

export type UiState = {
  source: Source
  startAt: number
  center: number
  resolvedView: 'line' | 'hidden' | 'full'
  filePath: string | null
  docRev: number
  wheel: number
  wheelBy: number
}

/** A row as the Client gets it: short keys keep the props small. */
export type ClientRow = {
  i: number
  k: Row['kind']
  t: string
  c: boolean
  no?: string
  s?: '+' | '-' | ' '
  r?: 'user' | 'assistant' | 'tool'
}

export type ClientThread = {
  id: string
  row: number
  tone: 'you' | 'claude' | 'draft'
  head: string
  body: string
  replies: { tone: 'you' | 'claude' | 'draft'; head: string; body: string }[]
  collapsed?: boolean
}

export type ReviewProps = {
  docKey: string
  startAt: number
  source: Source
  title: string
  status: string
  toSend: number
  unread: number
  error: string | null
  total: number
  rows: ClientRow[]
  threads: ClientThread[]
  wheel: number
  wheelBy: number
}

export type ChatIndex = { index: number; role: 'user' | 'assistant'; text: string }[]

declare module 'claude-code' {
  interface PluginState {
    'hunkyard-tui': {
      threads: Thread[]
      hunkyardThreads: Thread[]
      sent: string[]
      seen: string[]
      ui: UiState
      docs: { chat: Doc; diff: Doc; file: Doc }
      chatIndex: ChatIndex
      isOpen: boolean
    }
  }
}
