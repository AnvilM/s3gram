import { i18n } from '@/shared/i18n'
import { bytes, duration, number } from '@/shared/lib/format'
import type { PlacementWarning, WarningCode } from '../api/types'
import { botName, chatName } from './names'
import { counted } from './text'
import type { StatusData } from './useStatusData'

const DELETE_QUEUE_AGE_S = 3600
const INTENT_AGE_S = 3600
const EVENT_AGE_S = 60

export type NoticeSeverity = 'info' | 'warning' | 'error'

export type NoticeId =
  | 'botTokenRejected'
  | 'botForbidden'
  | 'chatNotFound'
  | 'botNotAdmin'
  | 'botCannotPost'
  | 'botCannotDelete'
  | 'linkUnchecked'
  | 'noUploadBot'
  | 'noInboxChat'
  | 'inboxWithoutBot'
  | 'noStorageChat'
  | 'noCopyBot'
  | 'storageWithoutBot'
  | 'copySourceUnreachable'
  | 'objectsUnavailable'
  | 'objectsHidden'
  | 'missingCopies'
  | 'copiesParked'
  | 'repairWaiting'
  | 'purgeFailed'
  | 'deletesRefused'
  | 'deleteQueueGrowing'
  | 'botRateLimited'
  | 'chatSendLimit'
  | 'unfinishedUploads'
  | 'writesDelayed'
  | 'poolEventsStuck'
  | 'storageEventsStuck'
  | 's3EventsStuck'
  | 'blobstoreDown'
  | 'tgpoolDown'
  | 's3Down'
  | 'noActiveKeys'

export type NoticeAction =
  | 'replaceToken'
  | 'openBot'
  | 'openChat'
  | 'openLinks'
  | 'checkPool'
  | 'configurePlacement'
  | 'openStorage'
  | 'showErrors'
  | 'openPool'
  | 'openLimits'
  | 'openBuckets'
  | 'retry'
  | 'openKeys'

export interface Notice {
  id: NoticeId
  /** id and entity, unique. */
  key: string
  severity: NoticeSeverity
  params: Record<string, string | number>
  count?: number
  action: NoticeAction
}

const RANK: Record<NoticeSeverity, number> = { error: 0, warning: 1, info: 2 }

/** The rules of the placement warnings, in the order of the list. */
const PLACEMENT: [WarningCode, NoticeId, NoticeSeverity, NoticeAction][] = [
  ['no_upload_bot', 'noUploadBot', 'error', 'configurePlacement'],
  ['no_inbox_chat', 'noInboxChat', 'error', 'configurePlacement'],
  ['inbox_without_upload_bot', 'inboxWithoutBot', 'error', 'openLinks'],
  ['no_storage_chat', 'noStorageChat', 'warning', 'configurePlacement'],
  ['no_copy_bot', 'noCopyBot', 'warning', 'configurePlacement'],
  ['storage_without_copy_bot', 'storageWithoutBot', 'warning', 'openLinks'],
  ['copy_source_unreachable', 'copySourceUnreachable', 'warning', 'openLinks'],
]

const byWarning = (a: PlacementWarning, b: PlacementWarning) =>
  (a.bucket ?? '').localeCompare(b.bucket ?? '') || (a.chat_id ?? 0) - (b.chat_id ?? 0)

/**
 * The notices of the page: errors, then warnings, then information. The data of a service that is down is
 * stale, so none of its rules apply.
 */
export function buildNotices(data: StatusData, now: number): Notice[] {
  const out: Notice[] = []
  const { down } = data

  function add(
    id: NoticeId,
    severity: NoticeSeverity,
    action: NoticeAction,
    params: Notice['params'] = {},
    entity: string | number = '',
    count?: number,
  ) {
    out.push({ id, key: `${id}:${entity}`, severity, action, params, count })
  }

  const bots = [...(data.bots ?? [])].sort((a, b) => a.id - b.id)
  const chats = [...(data.chats ?? [])].sort((a, b) => a.id - b.id)
  const botById = new Map(bots.map((bot) => [bot.id, bot]))
  const chatById = new Map(chats.map((chat) => [chat.id, chat]))

  if (!down.tgpool) {
    // A dead bot or chat explains all of its links, so their rules are silent.
    const links = [...(data.links ?? [])]
      .filter((l) => botById.get(l.bot_id)?.health !== 'dead' && chatById.get(l.chat_id)?.health !== 'dead')
      .sort((a, b) => a.bot_id - b.bot_id || a.chat_id - b.chat_id)

    const linkRule = (
      id: NoticeId,
      severity: NoticeSeverity,
      action: NoticeAction,
      applies: (link: (typeof links)[number]) => boolean,
    ) => {
      for (const link of links.filter(applies)) {
        const params = {
          bot: botName(botById.get(link.bot_id), link.bot_id),
          chat: chatName(chatById.get(link.chat_id), link.chat_id),
          botId: link.bot_id,
          chatId: link.chat_id,
        }
        add(id, severity, action, params, `${link.bot_id}:${link.chat_id}`)
      }
    }

    for (const bot of bots) {
      if (bot.health === 'dead' && bot.health_reason === 'unauthorized') {
        add('botTokenRejected', 'error', 'replaceToken', { bot: botName(bot, bot.id), botId: bot.id }, bot.id)
      }
    }
    linkRule('botForbidden', 'error', 'openBot', (l) => l.health === 'dead' && l.health_reason === 'forbidden')
    for (const chat of chats) {
      if (chat.health === 'dead' && chat.health_reason === 'chat_not_found') {
        add('chatNotFound', 'error', 'openChat', { chat: chatName(chat, chat.id), chatId: chat.id }, chat.id)
      }
    }
    linkRule(
      'botNotAdmin',
      'warning',
      'openLinks',
      (l) => l.health === 'dead' && l.health_reason !== 'forbidden' && l.health_reason !== 'no_post_right',
    )
    linkRule(
      'botCannotPost',
      'warning',
      'openLinks',
      (l) => l.health === 'dead' && l.health_reason === 'no_post_right',
    )
    linkRule('botCannotDelete', 'warning', 'openLinks', (l) => l.health === 'ok' && !l.can_delete)
    linkRule('linkUnchecked', 'warning', 'checkPool', (l) => l.health === 'pending')
  }

  if (!down.blobstore) {
    const warnings = [...(data.warnings ?? [])].sort(byWarning)
    for (const [code, id, severity, action] of PLACEMENT) {
      for (const warning of warnings.filter((w) => w.code === code)) {
        const bucket = warning.bucket ?? ''
        const params: Notice['params'] = {
          bucket,
          scope: bucket
            ? i18n.global.t('home.scope.bucket', { bucket })
            : i18n.global.t('home.scope.default'),
        }
        if (warning.chat_id !== null) {
          params.chat = chatName(chatById.get(warning.chat_id), warning.chat_id)
        }
        add(id, severity, action, params, `${bucket}:${warning.chat_id ?? ''}`)
      }
    }
  }

  const { availability } = data
  if (!down.s3 && availability) {
    const blocks = availability.unavailable_blobs
    if (availability.unavailable_objects > 0) {
      const count = availability.unavailable_objects
      const params = { n: number(count), blocks: counted('blocks', blocks) }
      add('objectsUnavailable', 'error', 'checkPool', params, '', count)
    }
    if (availability.hidden_objects > 0) {
      const count = availability.hidden_objects
      const params = { n: number(count), blocks: counted('blocks', availability.hidden_blobs) }
      add('objectsHidden', 'error', 'configurePlacement', params, '', count)
    }
  }

  if (!down.blobstore) {
    const missing = data.missing?.groups_missing_copy ?? 0
    if (missing > 0) {
      add('missingCopies', 'warning', 'openStorage', { n: number(missing) }, '', missing)
    }
    const parked = data.repair?.parked ?? 0
    if (parked > 0) add('copiesParked', 'warning', 'openLinks', { n: number(parked) }, '', parked)
    const due = data.repair?.due_now ?? 0
    if (due > 0) add('repairWaiting', 'warning', 'openStorage', { n: number(due) }, '', due)
    const failed = data.purge?.failed_groups ?? 0
    if (failed > 0) add('purgeFailed', 'warning', 'openStorage', { n: number(failed) }, '', failed)
  }

  if (!down.tgpool) {
    const deletes = (state: string) => data.deleteCounts?.find((c) => c.state === state)?.count ?? 0
    const refused = deletes('failed')
    if (refused > 0) {
      add('deletesRefused', 'warning', 'showErrors', { n: number(refused) }, '', refused)
    }
    const queued = deletes('pending') + deletes('parked')
    const age = data.deleteQueue?.oldest_age_seconds ?? 0
    if (queued > 0 && age >= DELETE_QUEUE_AGE_S) {
      const params = { files: counted('files', queued), age: duration(age), queued }
      add('deleteQueueGrowing', 'info', 'openPool', params)
    }
    for (const limit of [...(data.botLimits ?? [])].sort((a, b) => a.bot_id - b.bot_id)) {
      const left = limit.blocked_until ? Date.parse(limit.blocked_until) - now : 0
      if (left > 0) {
        const params = {
          bot: botName(botById.get(limit.bot_id), limit.bot_id),
          botId: limit.bot_id,
          duration: duration(Math.ceil(left / 1000)),
        }
        add('botRateLimited', 'info', 'openLimits', params, limit.bot_id)
      }
    }
    const pairs = [...(data.pairLimits ?? [])].sort((a, b) => a.chat_id - b.chat_id || a.bot_id - b.bot_id)
    for (const pair of pairs) {
      if (pair.limit_per_minute > 0 && pair.sends_last_minute >= pair.limit_per_minute) {
        const params = {
          sends: number(pair.sends_last_minute),
          limit: number(pair.limit_per_minute),
          chat: chatName(chatById.get(pair.chat_id), pair.chat_id),
        }
        add('chatSendLimit', 'info', 'openLimits', params, `${pair.chat_id}:${pair.bot_id}`)
      }
    }
  }

  if (!down.s3) {
    const { multipart, intents } = data
    if (multipart && multipart.uploads > 0) {
      const params = {
        n: number(multipart.uploads),
        parts: number(multipart.parts),
        size: bytes(multipart.bytes),
        age: duration(multipart.oldest_age_seconds ?? 0),
      }
      add('unfinishedUploads', 'info', 'openBuckets', params, '', multipart.uploads)
    }
    const age = intents?.oldest_age_seconds ?? 0
    if (intents && intents.rows > 0 && age >= INTENT_AGE_S) {
      const params = { records: number(intents.rows), age: duration(age), rows: intents.rows }
      add('writesDelayed', 'info', 'openStorage', params)
    }
  }

  const stuck = (box: { rows: number; oldest_age_seconds: number | null } | undefined) =>
    !!box && box.rows > 0 && (box.oldest_age_seconds ?? 0) >= EVENT_AGE_S

  const events = (box: { rows: number; oldest_age_seconds: number | null }) => ({
    rows: counted('events', box.rows),
    age: duration(box.oldest_age_seconds ?? 0),
  })

  if (!down.tgpool && stuck(data.poolOutbox)) {
    add('poolEventsStuck', 'warning', 'retry', events(data.poolOutbox!))
  }
  if (!down.blobstore && stuck(data.storageOutbox)) {
    add('storageEventsStuck', 'warning', 'retry', events(data.storageOutbox!))
  }
  if (!down.s3 && stuck(data.s3Outbox)) {
    const params = { ...events(data.s3Outbox!), attempts: number(data.s3Outbox!.attempts) }
    add('s3EventsStuck', 'warning', 'retry', params)
  }

  if (down.blobstore) add('blobstoreDown', 'error', 'retry')
  if (down.tgpool) add('tgpoolDown', 'error', 'retry')
  if (down.s3) add('s3Down', 'error', 'retry')

  if (!down.iam && data.keys && !data.keys.some((key) => key.status === 'active')) {
    add('noActiveKeys', 'info', 'openKeys')
  }

  // The sort is stable: inside a severity the order of the rules and of the entities stays.
  return out.sort((a, b) => RANK[a.severity] - RANK[b.severity])
}
