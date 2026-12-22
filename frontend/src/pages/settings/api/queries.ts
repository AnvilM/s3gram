import { type Query, useQuery } from '@tanstack/vue-query'
import type { Placement, PlacementWarning } from '@/entities/placement'
import type { Bot, Chat, Link } from '@/entities/pool'
import { api, errorStatus } from '@/shared/api'

const REFETCH_MS = 15_000

// An error state stays until "Retry"; stale data keeps being polled.
const settled = (q: Query<any, any, any, any>) =>
  !!q.state.error && (q.state.data === undefined || errorStatus(q.state.error) === 503)

const read = <R>(name: string, queryFn: () => Promise<R>) =>
  useQuery({
    queryKey: ['settings', name],
    queryFn,
    retry: false,
    networkMode: 'always',
    refetchInterval: (q) => (settled(q) ? false : REFETCH_MS),
    refetchOnWindowFocus: (q) => !settled(q),
    refetchOnReconnect: (q) => !settled(q),
  })

const list = <R>(name: string, path: string) =>
  read(name, async () => (await api<{ items: R[] }>(path)).items)

export function useSettingsQueries() {
  return {
    placement: read('placement', () => api<Placement>('/storage/placement')),
    warnings: list<PlacementWarning>('warnings', '/storage/warnings'),
    bots: list<Bot>('bots', '/pool/bots'),
    chats: list<Chat>('chats', '/pool/chats'),
    links: list<Link>('links', '/pool/links'),
  }
}
