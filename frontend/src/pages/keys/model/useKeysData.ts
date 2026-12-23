import { computed } from 'vue'
import { useDelayedFlag } from '@/shared/lib/delayed'
import { useKeysQuery } from '../api/queries'

const SKELETON_DELAY_MS = 200

export type PageMode = 'error' | 'load' | 'empty' | 'data'

export function useKeysData() {
  const query = useKeysQuery()

  // A failed refetch keeps the data that is on screen.
  const mode = computed<PageMode>(() => {
    const keys = query.data.value
    if (!keys) return query.error.value ? 'error' : 'load'
    return keys.length ? 'data' : 'empty'
  })

  const showSkeleton = useDelayedFlag(() => mode.value === 'load', SKELETON_DELAY_MS)

  return { keys: query.data, mode, showSkeleton, retry: () => query.refetch() }
}
