import { useTimeoutFn } from '@vueuse/core'
import { computed, shallowRef, watch } from 'vue'
import type { Placement, PlacementWarning } from '@/entities/placement'
import type { Bot, Chat, Link } from '@/entities/pool'
import { errorStatus } from '@/shared/api'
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
  /** A save was answered 503: blobstore has not read the pool state. */
  const unread = shallowRef(false)

  const mode = computed<PageMode>(() => {
    const failed =
      all.some((q) => q.error.value && q.data.value === undefined) ||
      [placement, warnings].some((q) => errorStatus(q.error.value) === 503)
    if (unread.value || failed) return 'error'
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

  const showSkeleton = shallowRef(false)
  const { start, stop } = useTimeoutFn(
    () => {
      showSkeleton.value = true
    },
    SKELETON_DELAY_MS,
    { immediate: false },
  )
  watch(
    () => mode.value === 'load',
    (loading) => {
      showSkeleton.value = false
      if (loading) start()
      else stop()
    },
    { immediate: true },
  )

  function retry() {
    unread.value = false
    return Promise.all(all.map((q) => q.refetch()))
  }

  function markUnread() {
    unread.value = true
  }

  return { mode, data, showSkeleton, retry, markUnread }
}
