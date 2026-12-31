import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { readonly, shallowRef } from 'vue'
import type { Placement } from '@/entities/placement'
import { api, errorStatus } from '@/shared/api'

const SAVE_TIMEOUT_MS = 10_000

export interface SaveVariables {
  next: Placement
  /** The pressed button: `remove:<role>:<id>`, `add` or `undo`. */
  pressed: string
}

interface SaveHandlers {
  /** The key of the toast that reports the failure. */
  onFail: (toast: 'conflict' | 'failed') => void
}

export function useSavePlacement({ onFail }: SaveHandlers) {
  const queryClient = useQueryClient()
  const pendingKey = shallowRef<string>()
  const queryKey = ['settings']

  const { mutate } = useMutation({
    mutationFn: ({ next }: SaveVariables) =>
      api<Placement>('/storage/placement', { method: 'PUT', body: next, timeout: SAVE_TIMEOUT_MS }),
    networkMode: 'always',
    async onSuccess(answer) {
      // A poll started before the save must not restore old lists. Cancelling reverts a query to its state
      // before the fetch, so it goes before the answer is written.
      await queryClient.cancelQueries({ queryKey })
      queryClient.setQueryData(['settings', 'placement'], answer)
      await queryClient.invalidateQueries({ queryKey })
    },
    onError(error) {
      const status = errorStatus(error)
      // A rejected token is handled by the API client.
      if (status === 401) return
      if (status === 422) {
        onFail('conflict')
        void queryClient.invalidateQueries({ queryKey })
      } else {
        onFail('failed')
      }
    },
    onSettled() {
      pendingKey.value = undefined
    },
  })

  /** Ignored while another save runs. `saved` runs after the data on screen is fresh. */
  function save(variables: SaveVariables, saved?: () => void) {
    if (pendingKey.value !== undefined) return
    pendingKey.value = variables.pressed
    mutate(variables, { onSuccess: saved })
  }

  return { save, pendingKey: readonly(pendingKey) }
}
