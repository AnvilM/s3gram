export interface BotLimit {
  bot_id: number
  blocked_until: string | null
}

export interface PairLimit {
  bot_id: number
  chat_id: number
  sends_last_minute: number
  limit_per_minute: number
  available_at: string
}

export interface CacheUsage {
  used_bytes: number
  max_bytes: number
  files: number
  downloads_in_flight: number
}

export type DeleteState = 'pending' | 'parked' | 'failed'

export interface DeleteCount {
  state: DeleteState
  count: number
}

export interface DeleteError {
  error: string
  count: number
}

export interface DeleteTask {
  id: number
  bot_id: number
  chat_id: number
  message_id: number
  state: DeleteState
  attempts: number
  next_attempt_at: string
  last_error: string
  created_at: string
}

export interface DeleteTaskPage {
  items: DeleteTask[]
  /** Empty on the last page. */
  next_cursor: string
}

export interface DeleteQueue {
  oldest_age_seconds: number | null
  attempts: number
}
