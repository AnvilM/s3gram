export interface Member { id: number; label: string; health: 'pending' | 'ok' | 'dead'; health_reason: string }
export type Bot = Member & { username: string }
export type Chat = Member & { type: 'inbox' | 'storage' }
export interface Pool { bots: Bot[]; chats: Chat[]; warnings: string[] | null }
export interface Members { upload_bot_ids: number[]; inbox_chat_ids: number[]; copy_bot_ids: number[]; storage_chat_ids: number[] }
export type Namespace = Members & { warnings: string[] | null }
