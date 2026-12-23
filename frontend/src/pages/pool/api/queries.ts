import { useInfiniteQuery } from '@tanstack/vue-query'
import { computed, type MaybeRefOrGetter, toValue } from 'vue'
import type { Placement, PlacementWarning } from '@/entities/placement'
import type { Bot, Chat, Link } from '@/entities/pool'
import { api, usePolledQuery } from '@/shared/api'
import type { Section } from '../model/hash'
import type { BotLimit, CacheUsage, DeleteCount, DeleteError, DeleteQueue, DeleteState, DeleteTaskPage, PairLimit } from './types'

interface ReadOptions {
  stopOnUnavailable?: boolean
  enabled?: MaybeRefOrGetter<boolean>
}

const read = <R>(
  name: string,
  queryFn: () => Promise<R>,
  { stopOnUnavailable = false, enabled }: ReadOptions = {},
) => usePolledQuery(['pool', name], queryFn, { stopOnUnavailable, enabled })

const object = <R>(name: string, path: string, options?: ReadOptions) =>
  read(name, () => api<R>(path), options)

const list = <R>(name: string, path: string, options?: ReadOptions) =>
  read(name, async () => (await api<{ items: R[] }>(path)).items, options)

export function usePoolQueries(
  section: MaybeRefOrGetter<Section>,
  entityOpen: MaybeRefOrGetter<boolean>,
) {
  const deletes = computed(() => toValue(section) === 'deletes')
  const load = computed(() => toValue(section) === 'load')
  const pairs = computed(() => load.value || toValue(entityOpen))
  // Both answer 503 until blobstore has read the pool.
  const scheme = { stopOnUnavailable: true }

  return {
    bots: list<Bot>('bots', '/pool/bots'),
    chats: list<Chat>('chats', '/pool/chats'),
    links: list<Link>('links', '/pool/links'),
    placement: object<Placement>('placement', '/storage/placement', scheme),
    warnings: list<PlacementWarning>('warnings', '/storage/warnings', scheme),
    deleteCounts: list<DeleteCount>('deleteCounts', '/pool/deletes/counts', { enabled: deletes }),
    deleteErrors: list<DeleteError>('deleteErrors', '/pool/deletes/errors', { enabled: deletes }),
    deleteQueue: object<DeleteQueue>('deleteQueue', '/pool/deletes/queue', { enabled: deletes }),
    cache: object<CacheUsage>('cache', '/pool/cache', { enabled: load }),
    botLimits: list<BotLimit>('botLimits', '/pool/limits/bots', { enabled: load }),
    pairLimits: list<PairLimit>('pairLimits', '/pool/limits/pairs', { enabled: pairs }),
  }
}

const TASKS_PAGE = 50

export function useDeleteTasks(state: DeleteState) {
  return useInfiniteQuery({
    queryKey: ['pool', 'tasks', state],
    queryFn: ({ pageParam }) => {
      const params = new URLSearchParams({ state, limit: String(TASKS_PAGE) })
      if (pageParam) params.set('cursor', pageParam)
      return api<DeleteTaskPage>(`/pool/deletes?${params}`)
    },
    initialPageParam: '',
    getNextPageParam: (page) => page.next_cursor || undefined,
    retry: false,
    networkMode: 'always',
  })
}
