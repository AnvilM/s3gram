import type { CreatedAccessKey } from '@/entities/access-key'

export type KeysDialog =
  | { kind: 'create' }
  | { kind: 'secret'; key: CreatedAccessKey }
  | { kind: 'key' | 'delete'; id: string }
