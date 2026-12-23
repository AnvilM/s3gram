import { useMutation, useQueryClient } from '@tanstack/vue-query'
import type { FetchError } from 'ofetch'
import { readonly, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AccessKey, CreatedAccessKey } from '@/entities/access-key'
import { api, errorStatus } from '@/shared/api'
import { KEYS_LIST } from '../api/queries'
import type { KeysDialog } from './dialogs'
import { isUnchanged, type KeyDraft, payloadOf } from './draft'

const WRITE_TIMEOUT_MS = 10_000

export interface Toast {
  /** Distinct for every toast, so that each one gets its own lifetime. */
  id: number
  tone: 'success' | 'error'
  message: string
}

/** The write that runs. */
export type Pending = 'create' | 'save' | 'toggle' | 'remove'

/** A refused form request: the fields that a 422 names, none for any other failure. */
export interface Rejection {
  fields: string[]
}

type Result<T> = { ok: true; value: T } | { ok: false; status: number | undefined; fields: string[] }

interface Flow {
  open: (next: KeysDialog) => Promise<void>
  close: () => Promise<void>
}

export function useKeyActions({ open, close }: Flow) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const pending = shallowRef<Pending>()
  const toast = shallowRef<Toast>()
  let lastId = 0

  // An answer may hold a secret, so nothing of it stays in a cache.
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

  async function refresh() {
    // A poll started before a change must not restore the old list.
    await queryClient.cancelQueries({ queryKey: KEYS_LIST })
    await queryClient.invalidateQueries({ queryKey: KEYS_LIST })
  }

  /** Puts an answer into the list without waiting for the next read. */
  async function patchList(change: (keys: AccessKey[]) => AccessKey[]) {
    await queryClient.cancelQueries({ queryKey: KEYS_LIST })
    queryClient.setQueryData<AccessKey[]>(KEYS_LIST, (keys) => keys && change(keys))
    // Observers are told in a later task; the focus return needs the list that is shown by then.
    await new Promise((resolve) => setTimeout(resolve))
    void queryClient.invalidateQueries({ queryKey: KEYS_LIST })
  }

  const replace = (next: AccessKey) =>
    patchList((keys) => keys.map((key) => (key.access_key_id === next.access_key_id ? next : key)))

  const drop = (id: string) => patchList((keys) => keys.filter((key) => key.access_key_id !== id))

  /** Ends the flow of a key that no longer exists. */
  async function dismiss() {
    await close()
    show('error', 'keys.toast.gone')
  }

  async function send<T>(request: () => Promise<T>): Promise<Result<T>> {
    try {
      return { ok: true, value: (await mutateAsync(request)) as T }
    } catch (error) {
      const { data } = error as FetchError<{ error?: { details?: { field: string }[] } }>
      const fields = data?.error?.details?.map((detail) => detail.field) ?? []
      return { ok: false, status: errorStatus(error), fields }
    } finally {
      reset()
    }
  }

  /** One write at a time: undefined when another one runs. */
  async function exclusive<R>(kind: Pending, work: () => Promise<R>): Promise<R | undefined> {
    if (pending.value) return undefined
    pending.value = kind
    try {
      return await work()
    } finally {
      pending.value = undefined
    }
  }

  function create(draft: KeyDraft) {
    return exclusive('create', async (): Promise<Rejection | undefined> => {
      const result = await send(() =>
        api<CreatedAccessKey>('/iam/access-keys', {
          method: 'POST',
          body: payloadOf(draft),
          timeout: WRITE_TIMEOUT_MS,
        }),
      )
      if (result.ok) {
        // The secret is shown before anything that can fail.
        await open({ kind: 'secret', key: result.value })
        void refresh()
        return undefined
      }
      // A rejected token is handled by the API client.
      if (result.status === 401) return undefined
      if (result.status === 422) return { fields: result.fields }
      // The key may have been created.
      void refresh()
      return { fields: [] }
    })
  }

  const patch = (id: string, body: Partial<AccessKey>) =>
    send(() =>
      api<AccessKey>(`/iam/access-keys/${id}`, { method: 'PATCH', body, timeout: WRITE_TIMEOUT_MS }),
    )

  function toggle(id: string, enabled: boolean) {
    return exclusive('toggle', async () => {
      const result = await patch(id, { status: enabled ? 'active' : 'disabled' })
      if (result.ok) {
        await replace(result.value)
        show('success', enabled ? 'keys.toast.enabled' : 'keys.toast.disabled')
      } else if (result.status === 404) {
        await drop(id)
        await dismiss()
      } else if (result.status !== 401) {
        show('error', 'keys.toast.toggleFailed')
      }
    })
  }

  function save(key: AccessKey, draft: KeyDraft) {
    return exclusive('save', async (): Promise<Rejection | undefined> => {
      if (isUnchanged(key, draft)) {
        await close()
        return undefined
      }
      const result = await patch(key.access_key_id, payloadOf(draft))
      if (result.ok) {
        await replace(result.value)
        await close()
        show('success', 'keys.toast.saved')
        return undefined
      }
      if (result.status === 401) return undefined
      if (result.status === 404) {
        await drop(key.access_key_id)
        await dismiss()
        return undefined
      }
      return { fields: result.status === 422 ? result.fields : [] }
    })
  }

  function remove(id: string) {
    return exclusive('remove', async () => {
      const result = await send(() =>
        api(`/iam/access-keys/${id}`, { method: 'DELETE', timeout: WRITE_TIMEOUT_MS }),
      )
      // A key that is already gone is deleted too.
      if (result.ok || result.status === 404) {
        await drop(id)
        await close()
        show('success', 'keys.toast.removed')
      } else if (result.status !== 401) {
        show('error', 'keys.toast.removeFailed')
      }
    })
  }

  return { pending: readonly(pending), toast, closeToast, copied, create, toggle, save, remove, dismiss }
}

export type KeyActions = ReturnType<typeof useKeyActions>
