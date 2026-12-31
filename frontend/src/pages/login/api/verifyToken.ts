import { api } from '@/shared/api'

/** Resolves when the gateway accepts the token. The route only reads the access keys. */
export const verifyToken = (value: string) =>
  api('/iam/access-keys', { headers: { Authorization: `Bearer ${value}` } })
