import type { History } from '@/entities/storage'
import { api } from '@/shared/api'

const DAY_MS = 86_400_000
/** The chart covers today and the six days before it, in UTC. */
const HISTORY_DAYS = 7

export async function writtenHistory() {
  const now = new Date()
  const today = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate())
  const answer = await api<History>('/storage/history', {
    query: {
      metric: 'written_bytes',
      step: 'day',
      from: new Date(today - (HISTORY_DAYS - 1) * DAY_MS).toISOString(),
      to: now.toISOString(),
    },
  })
  return answer.points
}
