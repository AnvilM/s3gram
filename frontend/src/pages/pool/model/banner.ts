import { botName, chatName } from '@/entities/pool'
import { isBroken, isUnchecked, linkOf } from './entityView'
import { schemePairs } from './scheme'
import type { PoolData } from './usePoolData'

export interface BannerAction {
  kind: 'token' | 'open' | 'check'
  target: 'bot' | 'chat'
  id: number
}

export interface Banner {
  tone: 'error' | 'warning'
  /** Key under `pool.banner`. */
  key: string
  params: Record<string, string>
  /** Keys under `pool.banner` of the sentences that tell what stops working. */
  consequences: string[]
  action: BannerAction
}

const problem = (
  tone: Banner['tone'],
  key: string,
  params: Banner['params'],
  action: BannerAction,
  consequences: string[] = [],
): Banner => ({ tone, key, params, action, consequences })

function deadBot({ bots, placement }: PoolData): Banner | undefined {
  const bot = bots.find((item) => item.health === 'dead')
  if (!bot) return undefined

  /** The bot has the role and no other bot of the role works. */
  const lost = (ids: number[]) =>
    ids.includes(bot.id) &&
    !bots.some((other) => other.id !== bot.id && other.health === 'ok' && ids.includes(other.id))
  const consequences: string[] = []
  if (placement && lost(placement.copy_bot_ids)) consequences.push('noCopies')
  if (placement && lost(placement.upload_bot_ids)) consequences.push('noUploads')

  return problem(
    'error',
    'tokenRejected',
    { name: botName(bot, bot.id) },
    { kind: 'token', target: 'bot', id: bot.id },
    consequences,
  )
}

function deadChat({ chats, placement }: PoolData): Banner | undefined {
  const chat = chats.find((item) => item.health === 'dead')
  if (!chat) return undefined

  const consequences: string[] = []
  if (placement?.inbox_chat_ids.includes(chat.id)) consequences.push('noInbox')
  else if (placement?.storage_chat_ids.includes(chat.id)) consequences.push('noStorage')

  return problem(
    'error',
    'chatNotFound',
    { name: chatName(chat, chat.id) },
    { kind: 'open', target: 'chat', id: chat.id },
    consequences,
  )
}

const alivePairs = ({ bots, chats, placement }: PoolData) =>
  placement
    ? schemePairs(placement, bots, chats).filter(
        ({ bot, chat }) => bot.health !== 'dead' && chat.health !== 'dead',
      )
    : []

function missingRights(data: PoolData): Banner | undefined {
  const pair = alivePairs(data).find(({ bot, chat }) => isBroken(linkOf(data.links, bot.id, chat.id)))
  if (!pair) return undefined
  return problem(
    'warning',
    'noRights',
    { bot: botName(pair.bot, pair.bot.id), chat: chatName(pair.chat, pair.chat.id) },
    { kind: 'open', target: 'bot', id: pair.bot.id },
  )
}

function unreachableSource({ chats, warnings }: PoolData): Banner | undefined {
  const chat = chats.find((item) =>
    warnings.some((w) => w.code === 'copy_source_unreachable' && w.chat_id === item.id),
  )
  if (!chat) return undefined
  return problem(
    'warning',
    'sourceUnreachable',
    { chat: chatName(chat, chat.id) },
    { kind: 'open', target: 'chat', id: chat.id },
  )
}

function unchecked(data: PoolData): Banner | undefined {
  const bot = data.bots.find((item) => item.health === 'pending')
  if (bot) {
    return problem(
      'warning',
      'uncheckedBot',
      { name: botName(bot, bot.id) },
      { kind: 'check', target: 'bot', id: bot.id },
    )
  }
  const chat = data.chats.find((item) => item.health === 'pending')
  if (chat) {
    return problem(
      'warning',
      'uncheckedChat',
      { name: chatName(chat, chat.id) },
      { kind: 'check', target: 'chat', id: chat.id },
    )
  }
  const pair = alivePairs(data).find((p) => isUnchecked(linkOf(data.links, p.bot.id, p.chat.id)))
  if (!pair) return undefined
  return problem(
    'warning',
    'uncheckedLink',
    { bot: botName(pair.bot, pair.bot.id), chat: chatName(pair.chat, pair.chat.id) },
    { kind: 'check', target: 'bot', id: pair.bot.id },
  )
}

/** The most important problem of the pool; the rules are in the order of importance. */
export function buildBanner(data: PoolData): Banner | undefined {
  for (const rule of [deadBot, deadChat, missingRights, unreachableSource, unchecked]) {
    const banner = rule(data)
    if (banner) return banner
  }
  return undefined
}
