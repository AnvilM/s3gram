/** Copies text; `anchor` is the pressed control. False when the browser refused. */
export async function copyText(text: string, anchor: HTMLElement): Promise<boolean> {
  if (window.isSecureContext && navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // Fall through to the selection copy.
    }
  }
  // A modal dialog makes the rest of the body inert, so the textarea goes inside it.
  const area = document.createElement('textarea')
  area.value = text
  area.readOnly = true
  area.style.position = 'fixed'
  area.style.opacity = '0'
  ;(anchor.closest('dialog') ?? document.body).append(area)
  area.select()
  const copied = document.execCommand('copy')
  area.remove()
  anchor.focus()
  return copied
}
