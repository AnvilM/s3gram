import { type Bot, botName, type Chat, chatName } from '@/entities/pool'
import type { Severity } from '@/shared/ui/badge'
import { type Role, ROLES } from './roles'
import type { PlacementData } from './usePlacementData'

export interface MemberView {
  id: number
  kind: 'bot' | 'chat'
  name: string
  meta: string
  /** A healthy entity has none. `key` is a full message key. */
  badge?: { key: string; tone: Severity }
}

const badge = (name: string, tone: Severity) => ({ key: `pool.badge.${name}`, tone })

const byId = (a: { id: number }, b: { id: number }) => a.id - b.id

/** `role` is absent for a bot without a role. */
function botView(bot: Bot, { placement, links }: PlacementData, role?: Role): MemberView {
  const username = bot.username ? `@${bot.username}` : ''
  let meta = ''
  if (bot.label) meta = username || String(bot.id)
  else if (username) meta = String(bot.id)

  const spec = role && ROLES[role]
  const chatIds = spec?.kind === 'bot' ? placement[spec.rightsIn] : []
  const noRights = links.some(
    (l) =>
      l.bot_id === bot.id &&
      chatIds.includes(l.chat_id) &&
      l.health === 'dead' &&
      l.health_reason !== 'chat_not_found',
  )

  const view: MemberView = { id: bot.id, kind: 'bot', name: botName(bot, bot.id), meta }
  if (bot.health === 'dead') view.badge = badge('tokenRejected', 'error')
  else if (bot.health === 'pending') view.badge = badge('unchecked', 'warning')
  else if (noRights) view.badge = badge('noChatRights', 'warning')
  return view
}

function chatView(chat: Chat): MemberView {
  const meta = chat.label ? String(chat.id) : ''
  const view: MemberView = { id: chat.id, kind: 'chat', name: chatName(chat, chat.id), meta }
  if (chat.health === 'dead') view.badge = badge('notFound', 'error')
  else if (chat.health === 'pending') view.badge = badge('unchecked', 'warning')
  return view
}

/** The entities that may take the role, ordered by id, split by whether they have it. */
function views(role: Role, data: PlacementData, assigned: boolean): MemberView[] {
  const spec = ROLES[role]
  const ids = data.placement[spec.field]
  const wanted = ({ id }: { id: number }) => ids.includes(id) === assigned

  if (spec.kind === 'bot') {
    return data.bots
      .filter(wanted)
      .sort(byId)
      .map((bot) => botView(bot, data, role))
  }
  // A member is shown whatever its type is; a candidate must have the type of the role.
  return data.chats
    .filter((chat) => wanted(chat) && (assigned || chat.type === spec.chatType))
    .sort(byId)
    .map(chatView)
}

export const members = (role: Role, data: PlacementData) => views(role, data, true)

export const candidates = (role: Role, data: PlacementData) => views(role, data, false)

/** Bots that are neither upload bots nor copy bots. */
export function unassigned(data: PlacementData): MemberView[] {
  const { upload_bot_ids, copy_bot_ids } = data.placement
  return data.bots
    .filter(({ id }) => !upload_bot_ids.includes(id) && !copy_bot_ids.includes(id))
    .sort(byId)
    .map((bot) => botView(bot, data))
}
