import type { Ref } from 'vue'

/** A read that one card of the page depends on. */
export interface Part<T = unknown> {
  data: Readonly<Ref<T | undefined>>
  error: Readonly<Ref<unknown>>
  refetch: () => unknown
}
