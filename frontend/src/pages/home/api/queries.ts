import { useQuery } from '@tanstack/vue-query'
import type { AccessKey } from '@/entities/access-key'
import type { Bucket, Dedup, Multipart } from '@/entities/bucket'
import type { PlacementWarning } from '@/entities/placement'
import type { Bot, Chat, DeleteCount, Link } from '@/entities/pool'
import type { ByteTotals, CopyCount, MissingCopies, Purge, Repair } from '@/entities/storage'
import { api } from '@/shared/api'
import { writtenHistory } from '@/widgets/written-chart'
import type * as T from './types'

const REFETCH_MS = 15_000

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

export function useStatusQueries() {
  return {
    bots: list<Bot>('bots', '/pool/bots'),
    chats: list<Chat>('chats', '/pool/chats'),
    links: list<Link>('links', '/pool/links'),
    botLimits: list<T.BotLimit>('botLimits', '/pool/limits/bots'),
    pairLimits: list<T.PairLimit>('pairLimits', '/pool/limits/pairs'),
    deleteCounts: list<DeleteCount>('deleteCounts', '/pool/deletes/counts'),
    deleteQueue: get<T.DeleteQueue>('deleteQueue', '/pool/deletes/queue'),
    poolOutbox: get<T.EventOutbox>('poolOutbox', '/pool/outbox'),
    warnings: list<PlacementWarning>('warnings', '/storage/warnings'),
    bytes: get<ByteTotals>('bytes', '/storage/bytes'),
    copies: list<CopyCount>('copies', '/storage/replication/copies'),
    missing: get<MissingCopies>('missing', '/storage/replication/missing'),
    repair: get<Repair>('repair', '/storage/repair'),
    purge: get<Purge>('purge', '/storage/purge'),
    history: read('history', writtenHistory),
    storageOutbox: get<T.EventOutbox>('storageOutbox', '/storage/outbox'),
    buckets: list<Bucket>('buckets', '/s3/buckets'),
    dedup: get<Dedup>('dedup', '/s3/dedup'),
    availability: get<T.Availability>('availability', '/s3/availability'),
    multipart: get<Multipart>('multipart', '/s3/multipart'),
    intents: get<T.Intents>('intents', '/s3/intents'),
    s3Outbox: get<T.S3Outbox>('s3Outbox', '/s3/outbox'),
    keys: list<AccessKey>('keys', '/iam/access-keys'),
  }
}

export type StatusQueries = ReturnType<typeof useStatusQueries>
export type StatusKey = keyof StatusQueries
