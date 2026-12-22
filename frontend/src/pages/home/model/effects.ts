import { i18n } from '@/shared/i18n'
import type { Severity } from '@/shared/ui/badge'
import type { Notice } from './notices'
import { counted, plural } from './text'

/** What a notice changes in one place of the dashboard. */
export interface Slot {
  value?: string
  note?: string
  level?: Severity
}

export type SlotName =
  | `bot:${number | '*'}`
  | `chat:${number | '*'}`
  | 'copy'
  | 'repair'
  | 'delete'
  | 'write'
  | 'copies'
  | 'objects'
  | 'size'
  | 'dedup'
  | 'chart'
  | 'buckets'

export type Slots = Partial<Record<SlotName, Slot>>

/** Fills the slots of the dashboard; the first notice that writes a slot wins. `notices` are sorted. */
export function buildEffects(notices: Notice[]): Slots {
  const { t } = i18n.global
  const slots: Slots = {}

  const fill = (name: SlotName, slot: Slot) => {
    slots[name] ??= slot
  }
  const badge = (name: SlotName, key: string, level: Severity, params: Record<string, unknown> = {}) =>
    fill(name, { value: t(key, params), level })
  const noData = () => ({ value: '—', note: t('home.metric.noData') })

  for (const { id, params, count = 0 } of notices) {
    const bot = `bot:${Number(params.botId)}` as const
    const chat = `chat:${Number(params.chatId)}` as const
    switch (id) {
      case 'botTokenRejected':
        badge(bot, 'pool.badge.tokenRejected', 'error')
        break
      case 'botForbidden':
        badge(bot, 'home.badge.forbidden', 'error')
        break
      case 'chatNotFound':
        badge(chat, 'pool.badge.notFound', 'error')
        break
      case 'botNotAdmin':
        badge(bot, 'pool.badge.noChatRights', 'warning')
        break
      case 'botCannotPost':
        badge(bot, 'home.badge.noPostRight', 'warning')
        break
      case 'botCannotDelete':
        badge(bot, 'home.badge.noDeleteRight', 'warning')
        break
      case 'linkUnchecked':
        badge(chat, 'pool.badge.unchecked', 'warning')
        break
      case 'noStorageChat':
      case 'noCopyBot':
        fill('copies', { value: '0%', note: t(`home.metric.${id}`) })
        break
      case 'objectsUnavailable':
        fill('objects', { note: plural('home.metric.unavailable', count) })
        break
      case 'objectsHidden':
        fill('objects', { note: plural('home.metric.hidden', count) })
        break
      case 'missingCopies':
        fill('copies', { note: plural('home.metric.withoutCopy', count) })
        fill('copy', { value: counted('groups', count), level: 'warning' })
        break
      case 'copiesParked':
        fill('copy', { value: plural('home.task.postponed', count), level: 'warning' })
        break
      case 'repairWaiting':
        fill('repair', { value: counted('groups', count), level: 'warning' })
        break
      case 'purgeFailed':
      case 'deletesRefused':
        fill('delete', { value: plural('home.task.failed', count), level: 'warning' })
        break
      case 'deleteQueueGrowing':
        fill('delete', { value: plural('home.task.queued', Number(params.queued)), level: 'warning' })
        break
      case 'botRateLimited':
        badge(bot, 'home.badge.paused', 'warning', { duration: params.duration })
        break
      case 'unfinishedUploads':
        fill('write', { value: plural('home.task.uploads', count), level: 'info' })
        break
      case 'writesDelayed':
        fill('write', { value: counted('records', Number(params.rows)), level: 'warning' })
        break
      case 'blobstoreDown':
        fill('size', noData())
        fill('copies', noData())
        fill('chart', { value: '—' })
        break
      case 'tgpoolDown':
        badge('bot:*', 'home.badge.unknown', 'warning')
        badge('chat:*', 'home.badge.unknown', 'warning')
        break
      case 's3Down':
        fill('objects', noData())
        fill('dedup', noData())
        fill('buckets', { value: t('home.buckets.noData') })
        break
    }
  }
  return slots
}
