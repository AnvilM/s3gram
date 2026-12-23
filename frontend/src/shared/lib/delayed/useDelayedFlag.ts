import { useTimeoutFn } from '@vueuse/core'
import { type MaybeRefOrGetter, shallowRef, toValue, watch } from 'vue'

/** True once `source` has stayed true for `delayMs`; false as soon as `source` is false. */
export function useDelayedFlag(source: MaybeRefOrGetter<boolean>, delayMs: number) {
  const flag = shallowRef(false)
  const { start, stop } = useTimeoutFn(
    () => {
      flag.value = true
    },
    delayMs,
    { immediate: false },
  )
  watch(
    () => toValue(source),
    (active) => {
      flag.value = false
      if (active) start()
      else stop()
    },
    { immediate: true },
  )
  return flag
}
