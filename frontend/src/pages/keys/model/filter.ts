import type { AccessKey, KeyStatus } from '@/entities/access-key'

export type StatusFilter = 'all' | KeyStatus

/** The keys of a status that match the query by name or ID, in their original order. */
export function filterKeys(keys: AccessKey[], status: StatusFilter, query: string): AccessKey[] {
  const needle = query.trim().toLowerCase()
  return keys.filter(
    (key) =>
      (status === 'all' || key.status === status) &&
      (key.name.toLowerCase().includes(needle) || key.access_key_id.toLowerCase().includes(needle)),
  )
}
