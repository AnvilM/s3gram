import type { AccessKey, KeyMode } from '@/entities/access-key'

const MAX_NAME_LENGTH = 100
const MAX_BUCKETS = 100

export interface KeyDraft {
  name: string
  mode: KeyMode
  scope: 'all' | 'selected'
  /** Kept while the scope is switched to all buckets and back. */
  buckets: string[]
}

/** The existing buckets, as far as they are known. */
export interface BucketCatalog {
  names: string[] | undefined
  failed: boolean
  retry: () => unknown
}

/** A key under `keys.form`. */
export type FieldProblem =
  | 'nameRequired'
  | 'nameInvalid'
  | 'bucketRequired'
  | 'bucketLimit'
  | 'bucketInvalid'

export const emptyDraft = (): KeyDraft => ({ name: '', mode: 'read-write', scope: 'all', buckets: [] })

export const draftOf = ({ name, mode, all_buckets, buckets }: AccessKey): KeyDraft => ({
  name,
  mode,
  scope: all_buckets ? 'all' : 'selected',
  buckets: [...buckets],
})

export const payloadOf = ({ name, mode, scope, buckets }: KeyDraft) => ({
  name: name.trim(),
  mode,
  all_buckets: scope === 'all',
  buckets: scope === 'all' ? [] : buckets,
})

/** True when saving the draft would leave the key as it is. */
export function isUnchanged(key: AccessKey, draft: KeyDraft) {
  const next = payloadOf(draft)
  return (
    next.name === key.name &&
    next.mode === key.mode &&
    next.all_buckets === key.all_buckets &&
    next.buckets.length === key.buckets.length &&
    next.buckets.every((bucket) => key.buckets.includes(bucket))
  )
}

export function nameProblem(value: string): FieldProblem | undefined {
  const name = value.trim()
  if (!name) return 'nameRequired'
  return [...name].length > MAX_NAME_LENGTH || /\p{Cc}/u.test(name) ? 'nameInvalid' : undefined
}

export function scopeProblem({ scope, buckets }: KeyDraft): FieldProblem | undefined {
  if (scope === 'all') return undefined
  if (!buckets.length) return 'bucketRequired'
  return buckets.length > MAX_BUCKETS ? 'bucketLimit' : undefined
}
