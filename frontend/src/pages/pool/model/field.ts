import { ref, shallowRef, watch } from 'vue'

/** A key under `pool.form` when the value cannot be sent. */
export type Rule = (value: string) => string | undefined

/** Validated on blur; after an error also while typing. */
export function useField(rule: Rule, initial = '') {
  const value = ref(initial)
  const error = shallowRef<string>()
  const check = () => (error.value = rule(value.value))
  watch(value, () => {
    if (error.value) check()
  })
  return { value, error, check }
}

export type Field = ReturnType<typeof useField>

export const labelRule: Rule = (value) => {
  const label = value.trim()
  return [...label].length > 64 || /\p{Cc}/u.test(label) ? 'labelInvalid' : undefined
}
