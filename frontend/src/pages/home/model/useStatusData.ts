import { computed } from 'vue'
import { useLastFailure } from '@/shared/api'
import { type StatusKey, type StatusQueries, useStatusQueries } from '../api/queries'

/** What is known about each route; undefined until it has answered. */
export type StatusValues = { [K in StatusKey]?: StatusQueries[K]['data']['value'] }

/** `down`: some request ended in a connection failure, so the backend is not responding. */
export type StatusData = StatusValues & { down: boolean }

/** No answer, or an answer of a server that cannot serve. */
const isConnectionFailure = (status: number | undefined) => status === undefined || status >= 500

export function useStatusData() {
  const queries = useStatusQueries()
  const keys = Object.keys(queries) as StatusKey[]
  const failures = Object.fromEntries(keys.map((key) => [key, useLastFailure(queries[key])])) as Record<
    StatusKey,
    ReturnType<typeof useLastFailure>
  >

  const connectionFailed = (key: StatusKey) => {
    const failure = failures[key].value
    return !!failure && isConnectionFailure(failure.status)
  }

  const data = computed<StatusData>(() => {
    const values = Object.fromEntries(
      keys.map((key) => [key, queries[key].data.value]),
    ) as StatusValues
    const down = keys.some(connectionFailed)
    return { ...values, down }
  })

  /** Every request ended in a connection failure. */
  const unreachable = computed(() => keys.every(connectionFailed))

  /** Some request has neither an answer nor an error yet. */
  const loading = computed(() =>
    keys.some((key) => queries[key].data.value === undefined && !failures[key].value),
  )

  /** The age of the page: the oldest answer among the requests that succeed; 0 when none does. */
  const updatedAt = computed(() => {
    const times = keys
      .filter((key) => !failures[key].value)
      .map((key) => queries[key].dataUpdatedAt.value)
      .filter((time) => time > 0)
    return times.length ? Math.min(...times) : 0
  })

  const refetchAll = () => Promise.all(keys.map((key) => queries[key].refetch()))

  return { data, unreachable, loading, updatedAt, refetchAll }
}
