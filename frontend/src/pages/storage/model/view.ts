import type { Component } from 'vue'
import type { Bucket, Dedup, Multipart } from '@/entities/bucket'
import { type Chat, chatName, type DeleteCount } from '@/entities/pool'
import type {
  ByteTotals,
  ChatCopies,
  CopyCount,
  MissingCopies,
  Packing,
  Purge,
  Repair,
} from '@/entities/storage'
import { counted, i18n, plural } from '@/shared/i18n'
import { Archive, Copy, KeyRound, Send, Trash2, Upload, Wrench } from '@/shared/icons'
import { bytes, bytesOf, number, relative, waitFor } from '@/shared/lib/format'

const VISIBLE_BUCKETS = 3

const t = (key: string, params: Record<string, unknown> = {}) => i18n.global.t(key, params)

export interface Stage {
  icon: Component
  label: string
  note: string
  size: string
  /** Percent of the largest stage. */
  width: number
}

export function pathStages(dedup: Dedup, totals: ByteTotals): Stage[] {
  const stages = [
    {
      icon: Archive,
      label: t('storage.path.objects'),
      note: t('storage.path.objectsNote'),
      value: dedup.unique_bytes + dedup.saved_bytes,
    },
    {
      icon: Copy,
      label: t('storage.path.unique'),
      note:
        dedup.saved_bytes > 0
          ? t('storage.path.uniqueSaved', { size: bytes(dedup.saved_bytes) })
          : t('storage.path.uniqueNote'),
      value: dedup.unique_bytes,
    },
    {
      icon: KeyRound,
      label: t('storage.path.encrypted'),
      note:
        totals.encryption_overhead > 0
          ? t('storage.path.encryptedAdded', { size: bytes(totals.encryption_overhead) })
          : t('storage.path.encryptedNote'),
      value: totals.stored,
    },
    {
      icon: Send,
      label: t('storage.path.telegram'),
      note: t('storage.path.telegramNote'),
      value: totals.physical,
    },
  ]
  const largest = Math.max(...stages.map((stage) => stage.value))
  return stages.map(({ value, ...stage }) => ({
    ...stage,
    size: bytes(value),
    width: largest ? (100 * value) / largest : 0,
  }))
}

export function protection(copies: CopyCount[], chatCopies: ChatCopies[], chats: Chat[]) {
  const total = copies.reduce((sum, item) => sum + item.groups, 0)
  const safe = copies
    .filter((item) => item.copies === '2' || item.copies === '3+')
    .reduce((sum, item) => sum + item.groups, 0)
  // Rounded down, so that an unprotected group never shows as 100%.
  const percent = total ? Math.floor((1000 * safe) / total) / 10 : 0
  const value = total ? `${number(percent)}%` : '—'
  return {
    value,
    text: total
      ? i18n.global.t(
          'storage.protection.text',
          { safe: number(safe), n: number(total) },
          { plural: total },
        )
      : t('storage.protection.none'),
    percent,
    meterLabel: t('storage.protection.meter', { percent: value }),
    chats: chatCopies.map((item) => ({
      id: item.chat_id,
      title: chatName(
        chats.find((chat) => chat.id === item.chat_id),
        item.chat_id,
      ),
      subtitle: t('storage.protection.chat', { size: bytes(item.bytes) }),
      missing: item.missing_groups,
    })),
  }
}

export interface QueueRow {
  icon: Component
  title: string
  description: string
  value: string
}

function repairRow({ groups_missing_copy: groups }: MissingCopies, repair: Repair): QueueRow {
  const description = () => {
    if (groups === 0) return t('storage.queue.repairNone')
    if (repair.oldest_due_age_seconds !== null) {
      return t('storage.queue.repairOldest', { duration: waitFor(repair.oldest_due_age_seconds) })
    }
    return repair.scheduled > 0 ? t('storage.queue.repairScheduled') : t('storage.queue.repairParked')
  }
  return {
    icon: Wrench,
    title: t('storage.queue.repair'),
    description: description(),
    value: groups === null ? '—' : counted('groups', groups),
  }
}

function deleteRow(purge: Purge, counts: DeleteCount[]): QueueRow {
  const count = (...states: DeleteCount['state'][]) =>
    counts
      .filter((item) => states.includes(item.state))
      .reduce((sum, item) => sum + item.count, 0)
  const description = () => {
    if (purge.failed_groups > 0) {
      return t('storage.queue.deleteNotAccepted', { groups: counted('groups', purge.failed_groups) })
    }
    const refused = count('failed')
    if (refused > 0) {
      return t('storage.queue.deleteRefused', { messages: counted('messages', refused) })
    }
    const queued = count('pending', 'parked')
    return queued > 0
      ? t('storage.queue.deleteQueued', { messages: counted('messages', queued) })
      : t('storage.queue.deleteOk')
  }
  return {
    icon: Trash2,
    title: t('storage.queue.delete'),
    description: description(),
    value: counted('groups', purge.waiting_groups),
  }
}

function uploadsRow(multipart: Multipart, now: number): QueueRow {
  return {
    icon: Upload,
    title: t('storage.queue.uploads'),
    description:
      multipart.uploads === 0
        ? t('storage.queue.uploadsNone')
        : t('storage.queue.uploadsNote', {
            size: bytes(multipart.bytes),
            time: relative(now - (multipart.oldest_age_seconds ?? 0) * 1000, now),
          }),
    value: number(multipart.uploads),
  }
}

export const queueRows = (
  input: {
    missing: MissingCopies
    repair: Repair
    purge: Purge
    deleteCounts: DeleteCount[]
    multipart: Multipart
  },
  now: number,
): QueueRow[] => [
  repairRow(input.missing, input.repair),
  deleteRow(input.purge, input.deleteCounts),
  uploadsRow(input.multipart, now),
]

export interface BucketView {
  name: string
  subtitle: string
  size: string
  bytes: number
  /** Bytes of all buckets. */
  total: number
  meterLabel: string
}

export function bucketViews(buckets: Bucket[]) {
  const total = buckets.reduce((sum, bucket) => sum + bucket.bytes, 0)
  const rows: BucketView[] = [...buckets]
    .sort((a, b) => b.bytes - a.bytes || a.bucket.localeCompare(b.bucket))
    .map((bucket) => ({
      name: bucket.bucket,
      subtitle: counted('objects', bucket.objects),
      size: bytes(bucket.bytes),
      bytes: bucket.bytes,
      total,
      meterLabel: t('storage.buckets.share', { name: bucket.bucket }),
    }))
  const rest = rows.slice(VISIBLE_BUCKETS)
  return {
    visible: rows.slice(0, VISIBLE_BUCKETS),
    rest,
    moreTitle: plural('storage.buckets.more', rest.length),
  }
}

export function packingView(packing: Packing) {
  return {
    packs: number(packing.packs),
    chunks: number(packing.chunks),
    useful: t('storage.packing.usefulValue', bytesOf(packing.live_bytes, packing.bytes)),
    share: packing.bytes ? Math.round((100 * packing.live_bytes) / packing.bytes) : 0,
  }
}
