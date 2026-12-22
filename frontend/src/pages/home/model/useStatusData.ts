import { computed, shallowRef, watch } from 'vue'
import { errorStatus } from '@/shared/api'
import { type StatusKey, type StatusQueries, useStatusQueries } from '../api/queries'

export type Service = 'tgpool' | 'blobstore' | 's3' | 'iam'

const SERVICE_OF: Record<StatusKey, Service> = {
  bots: 'tgpool',
  chats: 'tgpool',
  links: 'tgpool',
  botLimits: 'tgpool',
  pairLimits: 'tgpool',
  deleteCounts: 'tgpool',
  deleteQueue: 'tgpool',
  poolOutbox: 'tgpool',
  warnings: 'blobstore',
  bytes: 'blobstore',
  copies: 'blobstore',
  missing: 'blobstore',
  repair: 'blobstore',
  purge: 'blobstore',
  history: 'blobstore',
  storageOutbox: 'blobstore',
  buckets: 's3',
  dedup: 's3',
  availability: 's3',
  multipart: 's3',
  intents: 's3',
  s3Outbox: 's3',
  keys: 'iam',
}

/** What is known about each route; undefined until it has answered. */
export type StatusValues = { [K in StatusKey]?: StatusQueries[K]['data']['value'] }

export type StatusData = StatusValues & { down: Record<Service, boolean> }

/** No answer, or an answer of a server that cannot serve. */
const isConnectionFailure = (status: number | undefined) => status === undefined || status >= 500

/**
 * The status of the latest failed request of a query, until it succeeds. The query itself drops the error of
 * a route that never answered as soon as it asks again.
 */
function trackFailure(query: StatusQueries[StatusKey]) {
  const failure = shallowRef<{ status: number | undefined }>()
  watch(
    query.errorUpdatedAt,
    () => {
      if (query.error.value) failure.value = { status: errorStatus(query.error.value) }
    },
    { immediate: true },
  )
  watch(query.dataUpdatedAt, () => {
    failure.value = undefined
  })
  return failure
}

export function useStatusData() {
  const queries = useStatusQueries()
  const keys = Object.keys(queries) as StatusKey[]
  const failures = Object.fromEntries(keys.map((key) => [key, trackFailure(queries[key])])) as Record<
    StatusKey,
    ReturnType<typeof trackFailure>
  >

  // The warnings answer 503 while blobstore has not read the pool health yet; the service is up.
  const unread = (key: StatusKey) => key === 'warnings' && failures[key].value?.status === 503

  const connectionFailed = (key: StatusKey) => {
    const failure = failures[key].value
    return !!failure && !unread(key) && isConnectionFailure(failure.status)
  }

  const data = computed<StatusData>(() => {
    const values = Object.fromEntries(
      keys.map((key) => [key, unread(key) ? [] : queries[key].data.value]),
    ) as StatusValues
    const down: Record<Service, boolean> = { tgpool: false, blobstore: false, s3: false, iam: false }
    for (const key of keys) {
      if (connectionFailed(key)) down[SERVICE_OF[key]] = true
    }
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
