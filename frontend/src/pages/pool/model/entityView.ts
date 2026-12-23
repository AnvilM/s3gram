import type { Bot, Chat, Link } from '@/entities/pool'
import { chatsOfBot } from './scheme'
import type { PoolData } from './usePoolData'

export interface BadgeView {
  tone: 'error' | 'warning'
  /** Key under `pool.badge`. */
  key:
    | 'tokenRejected'
    | 'chatNotFound'
    | 'unchecked'
    | 'problems'
    | 'noPostRight'
    | 'noDeleteRight'
    | 'noChatRights'
    | 'notInChat'
}

export const linkOf = (links: Link[], botId: number, chatId: number) =>
  links.find((link) => link.bot_id === botId && link.chat_id === chatId)

/** A link that was checked and does not let the bot do its work. */
export const isBroken = (link: Link | undefined) =>
  !!link && (link.health === 'dead' || (link.health === 'ok' && !link.can_delete))

export const isUnchecked = (link: Link | undefined) => !link || link.health === 'pending'

export function botBadge(bot: Bot, data: PoolData): BadgeView | undefined {
  if (bot.health === 'dead') return { tone: 'error', key: 'tokenRejected' }
  if (bot.health === 'pending') return { tone: 'warning', key: 'unchecked' }
  if (!data.placement) return undefined

  const links = chatsOfBot(data.placement, bot.id, data.chats)
    .filter((chat) => chat.health !== 'dead')
    .map((chat) => linkOf(data.links, bot.id, chat.id))
  if (links.some(isBroken)) return { tone: 'warning', key: 'problems' }
  if (links.some(isUnchecked)) return { tone: 'warning', key: 'unchecked' }
  return undefined
}

export function chatBadge(chat: Chat): BadgeView | undefined {
  if (chat.health === 'dead') return { tone: 'error', key: 'chatNotFound' }
  if (chat.health === 'pending') return { tone: 'warning', key: 'unchecked' }
  return undefined
}

export interface PairState {
  /** Key under `pool.pair`. */
  text: string
  badge?: BadgeView
}

const warning = (text: string, key: BadgeView['key']): PairState => ({
  text,
  badge: { tone: 'warning', key },
})

/** By the reason of a link that does not work. */
const LINK_PROBLEMS: Record<string, PairState> = {
  no_post_right: warning('noPost', 'noPostRight'),
  member: warning('notAdmin', 'noChatRights'),
  restricted: warning('notAdmin', 'noChatRights'),
  left: warning('notInChat', 'notInChat'),
  kicked: warning('notInChat', 'notInChat'),
  forbidden: warning('forbidden', 'noChatRights'),
  chat_not_found: warning('unseen', 'noChatRights'),
}

export function pairState(bot: Bot, chat: Chat, link: Link | undefined): PairState {
  if (bot.health === 'dead') {
    return { text: 'tokenRejected', badge: { tone: 'error', key: 'tokenRejected' } }
  }
  if (chat.health === 'dead') {
    return { text: 'chatDead', badge: { tone: 'error', key: 'chatNotFound' } }
  }
  if (!link || link.health === 'pending') return warning('unchecked', 'unchecked')
  if (link.health === 'dead') return LINK_PROBLEMS[link.health_reason] ?? LINK_PROBLEMS.forbidden!
  return link.can_delete ? { text: 'ok' } : warning('noDelete', 'noDeleteRight')
}
