import { computed } from 'vue'
import type { Placement, PlacementWarning } from '@/entities/placement'
import type { Bot, Chat, Link } from '@/entities/pool'
import { useDelayedFlag } from '@/shared/lib/delayed'
import { useSettingsQueries } from '../api/queries'

const SKELETON_DELAY_MS = 200

export type PageMode = 'error' | 'load' | 'empty' | 'data'

export interface PlacementData {
  placement: Placement
  warnings: PlacementWarning[]
  bots: Bot[]
  chats: Chat[]
  links: Link[]
}

export function usePlacementData() {
  const queries = useSettingsQueries()
  const { placement, warnings, bots, chats } = queries
  const all = Object.values(queries)

  const mode = computed<PageMode>(() => {
    if (all.some((q) => q.error.value && q.data.value === undefined)) return 'error'
    if (all.some((q) => q.data.value === undefined)) return 'load'
    return bots.data.value?.length === 0 && chats.data.value?.length === 0 ? 'empty' : 'data'
  })

  const data = computed<PlacementData | undefined>(() =>
    mode.value === 'data'
      ? {
          placement: placement.data.value!,
          warnings: warnings.data.value!,
          bots: bots.data.value!,
          chats: chats.data.value!,
          links: queries.links.data.value!,
        }
      : undefined,
  )

  const showSkeleton = useDelayedFlag(() => mode.value === 'load', SKELETON_DELAY_MS)

  function retry() {
    return Promise.all(all.map((q) => q.refetch()))
  }

  return { mode, data, showSkeleton, retry }
}
