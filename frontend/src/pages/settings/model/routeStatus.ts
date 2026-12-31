import type { WarningCode } from '@/entities/placement'
import { type Bot, botName, type Chat, chatName } from '@/entities/pool'
import type { PlacementData } from './usePlacementData'

export type Route = 'upload' | 'copy'

export interface RouteStatus {
  level: 'error' | 'warning' | null
  /** `key` is a full message key; present when `level` is set. */
  reason?: { key: string; params: Record<string, string> }
}

/** The warnings of each route, in the order of priority. */
const WARNINGS: Record<Route, [WarningCode, string][]> = {
  upload: [['inbox_without_upload_bot', 'inboxWithoutBot']],
  copy: [
    ['storage_without_copy_bot', 'storageWithoutBot'],
    ['copy_source_unreachable', 'sourceUnreachable'],
  ],
}

const status = (
  level: 'error' | 'warning',
  reason: string,
  params: Record<string, string> = {},
): RouteStatus => ({ level, reason: { key: `settings.reason.${reason}`, params } })

/** The entities of a role list, ordered by id. */
const listed = <T extends { id: number }>(entities: T[], ids: number[]) =>
  entities.filter(({ id }) => ids.includes(id)).sort((a, b) => a.id - b.id)

export function routeStatus(route: Route, data: PlacementData): RouteStatus {
  const { placement, links } = data
  const upload = route === 'upload'
  const bots = listed(data.bots, upload ? placement.upload_bot_ids : placement.copy_bot_ids)
  const chats = listed(data.chats, upload ? placement.inbox_chat_ids : placement.storage_chat_ids)

  const link = (bot: Bot, chat: Chat) => links.find((l) => l.bot_id === bot.id && l.chat_id === chat.id)
  const works = (bot: Bot, chat: Chat) =>
    bot.health === 'ok' && chat.health === 'ok' && link(bot, chat)?.health === 'ok'

  // Copying follows the rule of the backend: a bot writes to the target and reads one of the other chats.
  const sources = listed(data.chats, [...placement.inbox_chat_ids, ...placement.storage_chat_ids])
  const copies = (target: Chat) => {
    const others = sources.filter((s) => s.id !== target.id)
    return bots.some(
      (b) => works(b, target) && (others.length === 0 || others.some((s) => works(b, s))),
    )
  }
  const possible = upload ? bots.some((b) => chats.some((c) => works(b, c))) : chats.some(copies)

  if (!possible) return errorOf()

  for (const [code, reason] of WARNINGS[route]) {
    const [first] = data.warnings
      .filter((w) => w.code === code)
      .map((w) => w.chat_id!)
      .sort((a, b) => a - b)
    if (first !== undefined) {
      const chat = data.chats.find((c) => c.id === first)
      return status('warning', reason, { chat: chatName(chat, first) })
    }
  }
  return { level: null }

  /** Why the route cannot work: the first matching rule. */
  function errorOf(): RouteStatus {
    if (!bots.length || !chats.length) {
      const missing = !bots.length && !chats.length ? 'NoBoth' : !bots.length ? 'NoBot' : 'NoChat'
      return status('error', `${route}${missing}`)
    }

    const tokenRejected = (bot: Bot) =>
      status('error', 'tokenRejected', { bot: botName(bot, bot.id) })
    const chatNotFound = (chat: Chat) =>
      status('error', 'chatNotFound', { chat: chatName(chat, chat.id) })

    if (bots.every((b) => b.health === 'dead')) return tokenRejected(bots[0]!)
    if (chats.every((c) => c.health === 'dead')) return chatNotFound(chats[0]!)
    if (!upload && bots.some((b) => chats.some((t) => works(b, t)))) return status('error', 'noSource')

    const pairs = bots.flatMap((bot) => chats.map((chat) => ({ bot, chat, link: link(bot, chat) })))
    const refused = pairs.find(
      (p) =>
        p.bot.health !== 'dead' &&
        p.chat.health !== 'dead' &&
        p.link?.health === 'dead' &&
        p.link.health_reason !== 'chat_not_found',
    )
    if (refused) {
      const { bot, chat } = refused
      return status('error', 'noRights', {
        bot: botName(bot, bot.id),
        chat: chatName(chat, chat.id),
      })
    }

    const unchecked =
      [...bots, ...chats].some((e) => e.health === 'pending') ||
      pairs.some((p) => !p.link || p.link.health === 'pending')
    if (unchecked) return status('error', 'unchecked')

    const deadBot = bots.find((b) => b.health === 'dead')
    if (deadBot) return tokenRejected(deadBot)
    const deadChat = chats.find((c) => c.health === 'dead')
    if (deadChat) return chatNotFound(deadChat)
    return status('error', 'noPair')
  }
}
