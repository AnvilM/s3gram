import { useQuery } from '@tanstack/vue-query'
import type { AccessKey } from '@/entities/access-key'
import type { Bucket } from '@/entities/bucket'
import type { PlacementWarning } from '@/entities/placement'
import type { Bot, Chat, Link } from '@/entities/pool'
import { api } from '@/shared/api'
import type * as T from './types'

const REFETCH_MS = 15_000
const DAY_MS = 86_400_000
/** The chart covers today and the six days before it, in UTC. */
const HISTORY_DAYS = 7

const read = <R>(key: string, queryFn: () => Promise<R>) =>
  useQuery({
    queryKey: ['status', key],
    queryFn,
    retry: false,
    refetchInterval: REFETCH_MS,
    // A lost network is a failed request here, not a paused one.
    networkMode: 'always',
  })

const get = <R>(key: string, path: string) => read(key, () => api<R>(path))

const list = <R>(key: string, path: string) =>
  read(key, async () => (await api<T.List<R>>(path)).items)

async function writtenHistory() {
  const now = new Date()
  const today = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate())
  const answer = await api<T.History>('/storage/history', {
    query: {
      metric: 'written_bytes',
      step: 'day',
      from: new Date(today - (HISTORY_DAYS - 1) * DAY_MS).toISOString(),
      to: now.toISOString(),
    },
  })
  return answer.points
}

export function useStatusQueries() {
  return {
    bots: list<Bot>('bots', '/pool/bots'),
    chats: list<Chat>('chats', '/pool/chats'),
    links: list<Link>('links', '/pool/links'),
    botLimits: list<T.BotLimit>('botLimits', '/pool/limits/bots'),
    pairLimits: list<T.PairLimit>('pairLimits', '/pool/limits/pairs'),
    deleteCounts: list<T.DeleteCount>('deleteCounts', '/pool/deletes/counts'),
    deleteQueue: get<T.DeleteQueue>('deleteQueue', '/pool/deletes/queue'),
    poolOutbox: get<T.EventOutbox>('poolOutbox', '/pool/outbox'),
    warnings: list<PlacementWarning>('warnings', '/storage/warnings'),
    bytes: get<T.ByteTotals>('bytes', '/storage/bytes'),
    copies: list<T.CopyCount>('copies', '/storage/replication/copies'),
    missing: get<T.MissingCopies>('missing', '/storage/replication/missing'),
    repair: get<T.Repair>('repair', '/storage/repair'),
    purge: get<T.Purge>('purge', '/storage/purge'),
    history: read('history', writtenHistory),
    storageOutbox: get<T.EventOutbox>('storageOutbox', '/storage/outbox'),
    buckets: list<Bucket>('buckets', '/s3/buckets'),
    dedup: get<T.Dedup>('dedup', '/s3/dedup'),
    availability: get<T.Availability>('availability', '/s3/availability'),
    multipart: get<T.Multipart>('multipart', '/s3/multipart'),
    intents: get<T.Intents>('intents', '/s3/intents'),
    s3Outbox: get<T.S3Outbox>('s3Outbox', '/s3/outbox'),
    keys: list<AccessKey>('keys', '/iam/access-keys'),
  }
}

export type StatusQueries = ReturnType<typeof useStatusQueries>
export type StatusKey = keyof StatusQueries
