import { useMutation } from '@tanstack/vue-query'
import { shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/shared/api'
import { counted } from '@/shared/i18n'
import type { PoolCheck } from '../api/types'

/** A check asks Telegram about every link, which takes longer than a read. */
const CHECK_TIMEOUT_MS = 60_000

interface Toast {
  /** Distinct for every toast, so that each one gets its own lifetime. */
  id: number
  tone: 'success' | 'error'
  message: string
}

/** Runs the pool check and reports its outcome; `settled` runs after every check. */
export function useCheckPool(settled: () => unknown) {
  const { t } = useI18n()
  const toast = shallowRef<Toast>()
  let lastId = 0

  function show(tone: Toast['tone'], message: string) {
    toast.value = { id: ++lastId, tone, message }
  }
  const fail = () => show('error', t('home.toast.checkFailed'))

  const { mutate, isPending } = useMutation({
    mutationFn: () =>
      api<PoolCheck>('/pool/check', { method: 'POST', body: {}, timeout: CHECK_TIMEOUT_MS }),
    networkMode: 'always',
    onSuccess({ checked, links }) {
      if (!checked) return fail()
      show('success', t('home.toast.checked', { links: counted('links', links.length) }))
    },
    onError: fail,
    onSettled: () => {
      settled()
    },
  })

  function check() {
    if (!isPending.value) mutate()
  }

  function closeToast() {
    toast.value = undefined
  }

  return { check, checking: isPending, toast, closeToast }
}
