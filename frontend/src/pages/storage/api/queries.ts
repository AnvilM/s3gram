import type { Bucket, Dedup, Multipart } from '@/entities/bucket'
import type { Chat, DeleteCount } from '@/entities/pool'
import type {
  ByteTotals,
  ChatCopies,
  CopyCount,
  MissingCopies,
  Packing,
  Purge,
  Repair,
} from '@/entities/storage'
import { api, usePolledQuery } from '@/shared/api'
import { writtenHistory } from '@/widgets/written-chart'

const read = <R>(name: string, queryFn: () => Promise<R>) =>
  usePolledQuery(['storage', name], queryFn, { stopOnUnavailable: false })

const get = <R>(name: string, path: string) => read(name, () => api<R>(path))

const list = <R>(name: string, path: string) =>
  read(name, async () => (await api<{ items: R[] }>(path)).items)

export function useStorageQueries() {
  return {
    dedup: get<Dedup>('dedup', '/s3/dedup'),
    buckets: list<Bucket>('buckets', '/s3/buckets'),
    multipart: get<Multipart>('multipart', '/s3/multipart'),
    bytes: get<ByteTotals>('bytes', '/storage/bytes'),
    copies: list<CopyCount>('copies', '/storage/replication/copies'),
    chatCopies: list<ChatCopies>('chatCopies', '/storage/replication/chats'),
    missing: get<MissingCopies>('missing', '/storage/replication/missing'),
    repair: get<Repair>('repair', '/storage/repair'),
    purge: get<Purge>('purge', '/storage/purge'),
    packing: get<Packing>('packing', '/storage/packing'),
    history: read('history', writtenHistory),
    chats: list<Chat>('chats', '/pool/chats'),
    deleteCounts: list<DeleteCount>('deleteCounts', '/pool/deletes/counts'),
  }
}

export type StorageQueries = ReturnType<typeof useStorageQueries>
export type StorageKey = keyof StorageQueries
