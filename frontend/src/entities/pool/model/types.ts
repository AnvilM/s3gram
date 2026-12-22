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
