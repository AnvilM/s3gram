import { type Ref, shallowRef, watch } from 'vue'
import { type FieldProblem, type KeyDraft, nameProblem, scopeProblem } from './draft'
import type { Rejection } from './useKeyActions'

export type KeyField = 'name' | 'buckets'

/** Checks the draft, sends it and puts the refusal where it belongs. */
export function useKeyForm(draft: Ref<KeyDraft>, focus: (field: KeyField) => void) {
  const nameError = shallowRef<FieldProblem>()
  const scopeError = shallowRef<FieldProblem>()
  /** The request failed for a reason that no field shows. */
  const failed = shallowRef(false)

  const checkName = () => (nameError.value = nameProblem(draft.value.name))

  // After an error a field is checked while it changes.
  watch(
    () => draft.value.name,
    () => {
      if (nameError.value) checkName()
    },
  )
  watch(
    () => [draft.value.scope, draft.value.buckets],
    () => {
      if (scopeError.value) scopeError.value = scopeProblem(draft.value)
    },
  )

  async function submit(send: () => Promise<Rejection | undefined>) {
    failed.value = false
    checkName()
    scopeError.value = scopeProblem(draft.value)
    if (nameError.value) return focus('name')
    if (scopeError.value) return focus('buckets')

    const rejection = await send()
    if (!rejection) return
    const name = rejection.fields.includes('name')
    const buckets = rejection.fields.includes('buckets')
    if (name) nameError.value = 'nameInvalid'
    if (buckets) scopeError.value = 'bucketInvalid'
    if (name) focus('name')
    else if (buckets) focus('buckets')
    else failed.value = true
  }

  return { nameError, scopeError, failed, checkName, submit }
}
