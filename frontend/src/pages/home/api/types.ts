/** Answers of the management routes the status page reads. */

export interface List<T> {
  items: T[]
}

export type Health = 'pending' | 'ok' | 'dead'

export interface Bot {
  id: number
  label: string
  username: string
  health: Health
  health_reason: string
}

export interface Chat {
  id: number
  label: string
  type: 'inbox' | 'storage'
  health: Health
  health_reason: string
}

export interface Link {
  bot_id: number
  chat_id: number
  health: Health
  health_reason: string
  can_delete: boolean
}

export interface BotLimit {
  bot_id: number
  blocked_until: string | null
}

export interface PairLimit {
  bot_id: number
  chat_id: number
  sends_last_minute: number
  limit_per_minute: number
}

export interface DeleteCount {
  state: 'pending' | 'parked' | 'failed'
  count: number
}

export interface DeleteQueue {
  oldest_age_seconds: number | null
}

export interface EventOutbox {
  rows: number
  oldest_age_seconds: number | null
}

export interface PoolCheck {
  checked: boolean
  links: Link[]
}

export type WarningCode =
  | 'no_upload_bot'
  | 'no_inbox_chat'
  | 'no_storage_chat'
  | 'no_copy_bot'
  | 'inbox_without_upload_bot'
  | 'storage_without_copy_bot'
  | 'copy_source_unreachable'

export interface PlacementWarning {
  /** null is the default namespace. */
  bucket: string | null
  code: WarningCode
  chat_id: number | null
}

export interface ByteTotals {
  plaintext: number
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
  parked: number | null
}

export interface Purge {
  failed_groups: number
}

export interface HistoryPoint {
  ts: string
  value: number
}

export interface History {
  points: HistoryPoint[]
}

export interface Bucket {
  bucket: string
  objects: number
  bytes: number
  damaged_objects: number
}

export interface Dedup {
  saved_bytes: number
}

export interface Availability {
  unavailable_blobs: number
  hidden_blobs: number
  unavailable_objects: number
  hidden_objects: number
}

export interface Multipart {
  uploads: number
  parts: number
  bytes: number
  oldest_age_seconds: number | null
}

export interface Intents {
  rows: number
  oldest_age_seconds: number | null
}

export interface S3Outbox {
  rows: number
  attempts: number
  oldest_age_seconds: number | null
}

export interface AccessKey {
  status: string
}

export interface PoolCheck {
  checked: boolean
  links: Link[]
}
