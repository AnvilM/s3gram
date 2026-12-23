export interface ByteTotals {
  plaintext: number
  stored: number
  encryption_overhead: number
  physical: number
}

export interface CopyCount {
  copies: string
  groups: number
}

export interface MissingCopies {
  groups_missing_copy: number | null
}

export interface Repair {
  due_now: number
  scheduled: number
  parked: number | null
  oldest_due_age_seconds: number | null
}

export interface Purge {
  waiting_groups: number
  failed_groups: number
}

export interface ChatCopies {
  chat_id: number
  bytes: number
  missing_groups: number
}

export interface Packing {
  packs: number
  chunks: number
  bytes: number
  live_bytes: number
}

export interface HistoryPoint {
  ts: string
  value: number
}

export interface History {
  points: HistoryPoint[]
}
