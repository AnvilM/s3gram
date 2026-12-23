import type { DeleteState } from '../api/types'

export type Target = 'bot' | 'chat'

export type PoolDialog =
  | { kind: 'entity' | 'delete' | 'token'; target: Target; id: number }
  | { kind: 'addBot' | 'addChat' }
  | { kind: 'tasks'; state: DeleteState }
