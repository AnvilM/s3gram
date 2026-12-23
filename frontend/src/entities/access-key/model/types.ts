export type KeyMode = 'read-write' | 'read-only'

export type KeyStatus = 'active' | 'disabled'

export interface AccessKey {
  access_key_id: string
  name: string
  status: KeyStatus
  mode: KeyMode
  all_buckets: boolean
  /** Sorted; empty when `all_buckets` is true. */
  buckets: string[]
  created_at: string
  updated_at: string
}

/** The answer of key creation, the only one that holds the secret. */
export interface CreatedAccessKey extends AccessKey {
  secret_access_key: string
}
