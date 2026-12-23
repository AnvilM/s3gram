import { type Ref, shallowRef, watch } from 'vue'
import { errorStatus } from './client'

interface TrackedQuery {
  error: Readonly<Ref<unknown>>
  errorUpdatedAt: Readonly<Ref<number>>
  dataUpdatedAt: Readonly<Ref<number>>
}

/**
 * The status of the latest failed request of a query, until it succeeds. The query itself drops the error of
 * a route that never answered as soon as it asks again.
 */
export function useLastFailure(query: TrackedQuery) {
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
