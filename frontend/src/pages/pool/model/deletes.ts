import type { DeleteError } from '../api/types'

export type DeleteReason = 'noRight' | 'tooOld'

/** Parts of the descriptions Telegram gives for a refused deletion; it has no machine code for them. */
const REASONS: [RegExp, DeleteReason][] = [
  [/not enough rights|have no rights|CHAT_ADMIN_REQUIRED/i, 'noRight'],
  [/message can'?t be deleted/i, 'tooOld'],
]

export const stripError = (error: string) =>
  error.replace(/^telegram error \d+: ((Bad Request|Forbidden): )?/, '')

export interface ReasonCount {
  /** Undefined for an error without a known reason; its `text` is shown as is. */
  reason: DeleteReason | undefined
  text: string
  count: number
}

/** The errors counted by reason, the most frequent first. */
export function reasonCounts(errors: DeleteError[]): ReasonCount[] {
  const counts = new Map<string, ReasonCount>()
  for (const { error, count } of errors) {
    const text = stripError(error)
    const reason = REASONS.find(([pattern]) => pattern.test(text))?.[1]
    const key = reason ?? text
    const known = counts.get(key)
    if (known) known.count += count
    else counts.set(key, { reason, text, count })
  }
  return [...counts.values()].sort((a, b) => b.count - a.count)
}
