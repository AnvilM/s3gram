import { type Query, useQuery } from '@tanstack/vue-query'
import type { MaybeRefOrGetter } from 'vue'
import { errorStatus } from './client'

const REFETCH_MS = 15_000

interface PolledOptions {
  /** A 503 stops the polling even when older data is there. */
  stopOnUnavailable: boolean
  enabled?: MaybeRefOrGetter<boolean>
}

/** A read that is polled. A stopped one stays in its error state until it is refetched. */
export function usePolledQuery<R>(
  queryKey: readonly string[],
  queryFn: () => Promise<R>,
  { stopOnUnavailable, enabled = true }: PolledOptions,
) {
  const stopped = (q: Query<any, any, any, any>) =>
    !!q.state.error &&
    (q.state.data === undefined || (stopOnUnavailable && errorStatus(q.state.error) === 503))

  return useQuery({
    queryKey,
    queryFn,
    enabled,
    retry: false,
    networkMode: 'always',
    refetchInterval: (q) => (stopped(q) ? false : REFETCH_MS),
    refetchOnWindowFocus: (q) => !stopped(q),
    refetchOnReconnect: (q) => !stopped(q),
  })
}
