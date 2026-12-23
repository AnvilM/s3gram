import { ref } from 'vue'
import type { Chat } from '@/entities/pool'
import { api } from '@/shared/api'
import { labelRule, useField } from './field'
import type { FieldName } from './failure'
import { useForm } from './useForm'
import { CHANGE_TIMEOUT_MS, type PoolActions } from './usePoolActions'

export function useChatForm(actions: PoolActions, focus: (name: FieldName) => void) {
  const type = ref<Chat['type']>('inbox')
  const id = useField((value) => {
    const trimmed = value.trim()
    const number = Number(trimmed)
    const valid = /^-?\d+$/.test(trimmed) && number !== 0 && Number.isSafeInteger(number)
    return valid ? undefined : 'chatIdInvalid'
  })
  const label = useField(labelRule)
  const form = useForm('addChat', actions, { id, label }, focus)

  function submit() {
    form.send(() =>
      api('/pool/chats', {
        method: 'POST',
        body: { id: Number(id.value.value.trim()), type: type.value, label: label.value.value.trim() },
        timeout: CHANGE_TIMEOUT_MS,
      }),
    )
  }

  return { type, id, label, submit, busy: form.busy, problem: form.problem }
}
