import { api } from '@/shared/api'
import { labelRule, useField } from './field'
import type { FieldName } from './failure'
import { useForm } from './useForm'
import { CHANGE_TIMEOUT_MS, type PoolActions } from './usePoolActions'

const TOKEN = /^[1-9]\d*:\S+$/

/** Adds a bot, or with `botId` replaces the token of that bot. */
export function useTokenForm(
  actions: PoolActions,
  focus: (name: FieldName) => void,
  botId?: number,
) {
  const token = useField((value) => {
    const trimmed = value.trim()
    if (!TOKEN.test(trimmed)) return 'tokenFormat'
    const foreign = botId !== undefined && trimmed.split(':')[0] !== String(botId)
    return foreign ? 'tokenOtherBot' : undefined
  })
  const label = useField(labelRule)
  const replacing = botId !== undefined
  const form = useForm(
    replacing ? 'token' : 'addBot',
    actions,
    replacing ? { token } : { token, label },
    focus,
  )

  function submit() {
    form.send(() =>
      api(replacing ? `/pool/bots/${botId}` : '/pool/bots', {
        method: replacing ? 'PATCH' : 'POST',
        body: replacing
          ? { token: token.value.value.trim() }
          : { token: token.value.value.trim(), label: label.value.value.trim() },
        timeout: CHANGE_TIMEOUT_MS,
      }),
    )
  }

  return { token, label, submit, busy: form.busy, problem: form.problem }
}
