import type { Bot, Chat } from '../api/types'

export const botName = (bot: Bot | undefined, id: number) => bot?.label || bot?.username || String(id)

export const chatName = (chat: Chat | undefined, id: number) => chat?.label || String(id)
