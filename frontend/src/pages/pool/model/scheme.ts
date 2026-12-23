import type { Placement } from '@/entities/placement'
import type { Bot, Chat } from '@/entities/pool'

/** The registered chats the placement gives a bot. */
export function chatsOfBot(placement: Placement, botId: number, chats: Chat[]): Chat[] {
  const ids = new Set([
    ...(placement.upload_bot_ids.includes(botId) ? placement.inbox_chat_ids : []),
    ...(placement.copy_bot_ids.includes(botId) ? placement.storage_chat_ids : []),
  ])
  return chats.filter((chat) => ids.has(chat.id))
}

/** The registered bots the placement gives a chat. */
export function botsOfChat(placement: Placement, chatId: number, bots: Bot[]): Bot[] {
  const ids = new Set([
    ...(placement.inbox_chat_ids.includes(chatId) ? placement.upload_bot_ids : []),
    ...(placement.storage_chat_ids.includes(chatId) ? placement.copy_bot_ids : []),
  ])
  return bots.filter((bot) => ids.has(bot.id))
}

/** Whether the placement names the entity. */
export const inScheme = (placement: Placement, target: 'bot' | 'chat', id: number) =>
  (target === 'bot'
    ? [placement.upload_bot_ids, placement.copy_bot_ids]
    : [placement.inbox_chat_ids, placement.storage_chat_ids]
  ).some((ids) => ids.includes(id))

/** Every (bot, chat) pair of the placement, in the order of the bots and then of the chats. */
export const schemePairs = (placement: Placement, bots: Bot[], chats: Chat[]) =>
  bots.flatMap((bot) => chatsOfBot(placement, bot.id, chats).map((chat) => ({ bot, chat })))
