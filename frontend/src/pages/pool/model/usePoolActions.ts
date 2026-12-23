import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { readonly, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, errorStatus } from '@/shared/api'
import { type Failure, failureOf } from './failure'
import type { Target } from './dialogs'

/** Registration, changes and checks ask Telegram about the links before they answer. */
export const CHANGE_TIMEOUT_MS = 60_000
const DELETE_TIMEOUT_MS = 10_000

export interface Toast {
  /** Distinct for every toast, so that each one gets its own lifetime. */
  id: number
  tone: 'success' | 'error'
  message: string
}

/** The pressed button that waits for its request. */
export type Pending = 'form' | 'delete' | 'check' | 'banner'

type Result<T> = { ok: true; value: T } | { ok: false; error: unknown }

export function usePoolActions(closeDialog: () => Promise<void>) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const pending = shallowRef<ReadonlySet<Pending>>(new Set())
  const toast = shallowRef<Toast>()
  let lastId = 0

  // The request may carry a token, so nothing of it stays after it settles.
  const { mutateAsync, reset } = useMutation({
    mutationFn: (request: () => Promise<unknown>) => request(),
    networkMode: 'always',
    gcTime: 0,
  })

  function show(tone: Toast['tone'], key: string) {
    toast.value = { id: ++lastId, tone, message: t(key) }
  }

  function closeToast() {
    toast.value = undefined
  }

  function copied(ok: boolean) {
    show(ok ? 'success' : 'error', ok ? 'copy.done' : 'copy.failed')
  }

  async function refetch() {
    // A poll started before a change must not restore old lists.
    await queryClient.cancelQueries({ queryKey: ['pool'] })
    await queryClient.invalidateQueries({ queryKey: ['pool'] })
  }

  /** Undefined when the button already waits. A successful request is followed by fresh data. */
  async function run<T>(key: Pending, request: () => Promise<T>): Promise<Result<T> | undefined> {
    if (pending.value.has(key)) return undefined
    pending.value = new Set([...pending.value, key])
    try {
      const value = (await mutateAsync(request)) as T
      await refetch()
      return { ok: true, value }
    } catch (error) {
      return { ok: false, error }
    } finally {
      pending.value = new Set([...pending.value].filter((other) => other !== key))
      reset()
    }
  }

  /** A request of a form. Returns the failure that the form has to show. */
  async function change(
    request: () => Promise<unknown>,
    { done, existing }: { done: 'added' | 'saved'; existing: boolean },
  ): Promise<Failure | undefined> {
    const result = await run('form', request)
    if (!result) return undefined
    if (result.ok) {
      await closeDialog()
      show('success', `pool.toast.${done}`)
      return undefined
    }
    const failure = failureOf(result.error)
    // A rejected token is handled by the API client.
    if (failure.status === 401) return undefined
    if (existing && failure.status === 404) {
      await closeDialog()
      show('error', 'pool.toast.gone')
      void refetch()
      return undefined
    }
    return failure
  }

  async function check(target: Target, id: number, key: 'check' | 'banner') {
    const result = await run(key, () =>
      api<{ checked: boolean }>('/pool/check', {
        method: 'POST',
        body: target === 'bot' ? { bot_ids: [id] } : { chat_ids: [id] },
        timeout: CHANGE_TIMEOUT_MS,
      }),
    )
    if (!result) return
    if (result.ok) {
      if (result.value.checked) show('success', 'pool.toast.checked')
      else show('error', 'pool.toast.partial')
      return
    }
    const status = errorStatus(result.error)
    if (status === 401) return
    show('error', 'pool.toast.checkFailed')
    if (status === 422) void refetch()
  }

  async function remove(target: Target, id: number) {
    const result = await run('delete', () =>
      api(`/pool/${target}s/${id}`, { method: 'DELETE', timeout: DELETE_TIMEOUT_MS }),
    )
    if (!result) return
    if (result.ok) {
      await closeDialog()
      show('success', 'pool.toast.removed')
      return
    }
    const status = errorStatus(result.error)
    if (status === 401) return
    if (status === 404) {
      await closeDialog()
      void refetch()
    } else {
      show('error', 'pool.toast.removeFailed')
    }
  }

  return { pending: readonly(pending), toast, closeToast, copied, refetch, change, check, remove }
}

export type PoolActions = ReturnType<typeof usePoolActions>
