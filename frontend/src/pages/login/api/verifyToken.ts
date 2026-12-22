import { api } from '@/shared/api'

/** Resolves when the gateway accepts the token. The route needs only `iam` behind the gateway. */
export const verifyToken = (value: string) =>
  api('/iam/access-keys', { headers: { Authorization: `Bearer ${value}` } })
