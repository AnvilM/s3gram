import type { Placement } from '@/entities/placement'
import type { Chat } from '@/entities/pool'

export type Role = 'uploadBot' | 'inboxChat' | 'copyBot' | 'storageChat'

export type RoleSpec =
  /** `rightsIn`: the list of the chats in which a bot of this role needs rights. */
  | { kind: 'bot'; field: keyof Placement; rightsIn: keyof Placement }
  | { kind: 'chat'; field: keyof Placement; chatType: Chat['type'] }

export const ROLES: Record<Role, RoleSpec> = {
  uploadBot: { kind: 'bot', field: 'upload_bot_ids', rightsIn: 'inbox_chat_ids' },
  inboxChat: { kind: 'chat', field: 'inbox_chat_ids', chatType: 'inbox' },
  copyBot: { kind: 'bot', field: 'copy_bot_ids', rightsIn: 'storage_chat_ids' },
  storageChat: { kind: 'chat', field: 'storage_chat_ids', chatType: 'storage' },
}
