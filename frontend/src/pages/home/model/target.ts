import type { Notice, NoticeAction } from './notices'

/** The actions that lead to another page. */
export type LinkAction = Exclude<NoticeAction, 'checkPool' | 'retry'>

/** The page, and the card or dialog on it, that a notice leads to. */
export function target({ action, params }: Notice & { action: LinkAction }): string {
  const bot = `/pool#bot-${params.botId}`
  const chat = `/pool#chat-${params.chatId}`
  switch (action) {
    case 'replaceToken':
      return `/pool#token-${params.botId}`
    case 'openBot':
      return bot
    case 'openChat':
      return chat
    case 'openLinks':
      // A link notice names its bot, a placement one only its chat, the parked copies neither.
      if (params.botId !== undefined) return bot
      return params.chatId !== undefined ? chat : '/pool#chats'
    case 'openPool':
      return '/pool#deletes'
    case 'openLimits':
      return '/pool#load'
    case 'showErrors':
      return '/pool#failed'
    case 'openSettings':
      return '/settings'
    case 'openStorage':
      return '/storage'
    case 'openKeys':
      return '/keys'
  }
}
