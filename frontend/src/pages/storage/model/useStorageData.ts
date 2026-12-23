import { computed } from 'vue'
import { useLastFailure } from '@/shared/api'
import { type StorageKey, type StorageQueries, useStorageQueries } from '../api/queries'

export type StorageData = { [K in StorageKey]: NonNullable<StorageQueries[K]['data']['value']> }

export type StorageMode = 'error' | 'load' | 'empty' | 'data'

const isEmpty = (data: StorageData) =>
  data.buckets.every((bucket) => bucket.objects === 0) &&
  data.multipart.uploads === 0 &&
  data.bytes.physical === 0 &&
  data.deleteCounts.reduce((sum, item) => sum + item.count, 0) === 0

export function useStorageData() {
  const queries = useStorageQueries()
  const keys = Object.keys(queries) as StorageKey[]
  const failures = Object.fromEntries(keys.map((key) => [key, useLastFailure(queries[key])])) as Record<
    StorageKey,
    ReturnType<typeof useLastFailure>
  >

  /** Present once every route has answered. */
  const data = computed(() => {
    if (keys.some((key) => queries[key].data.value === undefined)) return undefined
    return Object.fromEntries(keys.map((key) => [key, queries[key].data.value])) as StorageData
  })

  const failed = computed(() =>
    keys.some((key) => queries[key].data.value === undefined && !!failures[key].value),
  )

  const mode = computed<StorageMode>(() => {
    if (failed.value) return 'error'
    if (!data.value) return 'load'
    return isEmpty(data.value) ? 'empty' : 'data'
  })

  /** The age of the page: the oldest answer among the requests that succeed; 0 when none does. */
  const updatedAt = computed(() => {
    const times = keys
      .filter((key) => !failures[key].value)
      .map((key) => queries[key].dataUpdatedAt.value)
      .filter((time) => time > 0)
    return times.length ? Math.min(...times) : 0
  })

  const refetchAll = () => Promise.all(keys.map((key) => queries[key].refetch()))

  return { data, mode, updatedAt, refetchAll }
}
