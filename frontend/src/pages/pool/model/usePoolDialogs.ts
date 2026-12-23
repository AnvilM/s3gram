import { useEventListener } from '@vueuse/core'
import { nextTick, shallowRef } from 'vue'
import type { DeleteState } from '../api/types'

export type Target = 'bot' | 'chat'

export type PoolDialog =
  | { kind: 'entity' | 'rename' | 'delete' | 'token'; target: Target; id: number }
  | { kind: 'addBot' | 'addChat' }
  | { kind: 'tasks'; state: DeleteState }

/** The single open dialog of the page. A flow may go through several dialogs, one after another. */
export function usePoolDialogs() {
  const dialog = shallowRef<PoolDialog | null>(null)
  /** Not every browser focuses a pressed button, so the press itself is remembered. */
  let pressed: HTMLElement | null = null
  let opener: HTMLElement | null = null

  useEventListener(
    document,
    'click',
    (event) => {
      pressed = (event.target as Element).closest<HTMLElement>('button, a')
    },
    { capture: true },
  )

  /** `fromLink`: nothing on the page opened the flow. */
  async function open(next: PoolDialog, { fromLink = false } = {}) {
    if (dialog.value) {
      dialog.value = null
      await nextTick()
    } else {
      opener = fromLink ? null : pressed
    }
    dialog.value = next
  }

  /** Ends the flow and returns the focus to what started it. */
  async function close() {
    if (!dialog.value) return
    dialog.value = null
    await nextTick()
    const target = opener?.isConnected ? opener : document.querySelector<HTMLElement>('h1')
    target?.focus()
  }

  return { dialog, open, close }
}
