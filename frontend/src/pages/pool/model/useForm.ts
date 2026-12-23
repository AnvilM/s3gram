import { computed, shallowRef } from 'vue'
import type { Field } from './field'
import { type FieldName, type FormKind, type Problem, problemOf } from './failure'
import type { PoolActions } from './usePoolActions'

/** Checks the fields, sends the request and puts its failure where it belongs. */
export function useForm(
  kind: FormKind,
  actions: PoolActions,
  fields: Partial<Record<FieldName, Field>>,
  focus: (name: FieldName) => void,
) {
  const problem = shallowRef<Problem>()
  const busy = computed(() => actions.pending.value.has('form'))

  async function send(request: () => Promise<unknown>) {
    if (busy.value) return
    problem.value = undefined
    const names = Object.keys(fields) as FieldName[]
    // Every field is checked, so that every error shows.
    const invalid = names.filter((name) => fields[name]!.check())
    if (invalid[0]) return focus(invalid[0])

    const failure = await actions.change(request, {
      done: kind === 'addBot' || kind === 'addChat' ? 'added' : 'saved',
      existing: kind === 'rename' || kind === 'token',
    })
    if (!failure) return
    const next = problemOf(failure, kind)
    const field = next.field && fields[next.field]
    if (field) {
      field.error.value = next.key
      focus(next.field!)
    } else {
      problem.value = next
    }
    // The change may have been applied.
    if (next.key === 'saveFailed') void actions.refetch()
  }

  return { send, busy, problem }
}
