import type { FetchError } from 'ofetch'
import { errorStatus } from '@/shared/api'

export interface Failure {
  /** Undefined when there was no answer. */
  status: number | undefined
  /** The fields a 422 names. */
  fields: string[]
  retryAfter: string | null
}

export function failureOf(error: unknown): Failure {
  const { data, response } = error as FetchError<{ error?: { details?: { field: string }[] } }>
  return {
    status: errorStatus(error),
    fields: data?.error?.details?.map((detail) => detail.field) ?? [],
    retryAfter: response?.headers.get('Retry-After') ?? null,
  }
}

export type FormKind = 'addBot' | 'addChat' | 'rename' | 'token'
export type FieldName = 'token' | 'id' | 'label'

export interface Problem {
  /** The field that shows the message; without one it stands above the actions. */
  field?: FieldName
  /** Key under `pool.form`. */
  key: string
  params?: Record<string, string>
}

const INVALID: Record<FieldName, string> = {
  token: 'tokenRejected',
  id: 'chatIdInvalid',
  label: 'labelInvalid',
}

export function problemOf({ status, fields, retryAfter }: Failure, kind: FormKind): Problem {
  if (status === 409 && kind === 'addBot') return { field: 'token', key: 'botExists' }
  if (status === 409 && kind === 'addChat') return { field: 'id', key: 'chatExists' }
  if (status === 422) {
    const field = (Object.keys(INVALID) as FieldName[]).find((name) => fields.includes(name))
    if (field) return { field, key: INVALID[field] }
  }
  if (status === 503 && (kind === 'addBot' || kind === 'token')) return { key: 'telegramDown' }
  if (status === 429 && retryAfter) return { key: 'retryAfter', params: { n: retryAfter } }
  return { key: 'saveFailed' }
}
