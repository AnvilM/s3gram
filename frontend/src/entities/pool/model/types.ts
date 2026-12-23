export type Health = 'pending' | 'ok' | 'dead'

export interface Bot {
  id: number
  label: string
  username: string
  health: Health
  health_reason: string
  health_since: string
  created_at: string
}

export interface Chat {
  id: number
  label: string
  type: 'inbox' | 'storage'
  health: Health
  health_reason: string
  health_since: string
  created_at: string
}

export interface Link {
  bot_id: number
  chat_id: number
  health: Health
  health_reason: string
  can_post: boolean
  can_delete: boolean
  checked_at: string | null
}

export interface DeleteCount {
  state: 'pending' | 'parked' | 'failed'
  count: number
}
