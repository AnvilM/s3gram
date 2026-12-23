import { useEventListener } from '@vueuse/core'
import { nextTick, shallowRef } from 'vue'

/** The single open dialog of a page. A flow may go through several dialogs, one after another. */
export function useDialogFlow<T>() {
  const dialog = shallowRef<T | null>(null)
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
  async function open(next: T, { fromLink = false } = {}) {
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
