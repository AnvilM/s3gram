import { type Query, useQuery } from '@tanstack/vue-query'
import type { MaybeRefOrGetter } from 'vue'

const REFETCH_MS = 15_000

interface PolledOptions {
  enabled?: MaybeRefOrGetter<boolean>
}

/** A read that is polled. One that fails before any data stays in its error state until it is refetched. */
export function usePolledQuery<R>(
  queryKey: readonly string[],
  queryFn: () => Promise<R>,
  { enabled = true }: PolledOptions = {},
) {
  const stopped = (q: Query<any, any, any, any>) => !!q.state.error && q.state.data === undefined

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
