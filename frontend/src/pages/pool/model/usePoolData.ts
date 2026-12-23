import { computed, type MaybeRefOrGetter } from 'vue'
import type { Placement, PlacementWarning } from '@/entities/placement'
import type { Bot, Chat, Link } from '@/entities/pool'
import { errorStatus } from '@/shared/api'
import { useDelayedFlag } from '@/shared/lib/delayed'
import { usePoolQueries } from '../api/queries'
import type { Section } from './hash'

const SKELETON_DELAY_MS = 200

export type PageMode = 'error' | 'load' | 'empty' | 'data'

export interface PoolData {
  bots: Bot[]
  chats: Chat[]
  links: Link[]
  /** Undefined while it is not received. */
  placement: Placement | undefined
  warnings: PlacementWarning[]
}

const byId = <T extends { id: number }>(items: T[]) => [...items].sort((a, b) => a.id - b.id)

export function usePoolData(
  section: MaybeRefOrGetter<Section>,
  entityOpen: MaybeRefOrGetter<boolean>,
) {
  const queries = usePoolQueries(section, entityOpen)
  const { bots, chats, links, placement, warnings } = queries
  const core = [bots, chats, links]

  const mode = computed<PageMode>(() => {
    if (core.some((q) => q.error.value && q.data.value === undefined)) return 'error'
    if (core.some((q) => q.data.value === undefined)) return 'load'
    return bots.data.value?.length === 0 && chats.data.value?.length === 0 ? 'empty' : 'data'
  })

  /** A 503 makes older data of the scheme void. */
  const known = <T>(q: { data: { value: T | undefined }; error: { value: unknown } }) =>
    errorStatus(q.error.value) === 503 ? undefined : q.data.value

  const data = computed<PoolData | undefined>(() =>
    mode.value === 'data'
      ? {
          bots: byId(bots.data.value!),
          chats: byId(chats.data.value!),
          links: links.data.value!,
          placement: known<Placement>(placement),
          warnings: known<PlacementWarning[]>(warnings) ?? [],
        }
      : undefined,
  )

  const showSkeleton = useDelayedFlag(() => mode.value === 'load', SKELETON_DELAY_MS)

  /** Reads everything that is enabled again. */
  function retry() {
    const enabled = Object.values(queries).filter((q) => q.isEnabled.value)
    return Promise.all(enabled.map((q) => q.refetch()))
  }

  return { mode, data, showSkeleton, retry, queries }
}
