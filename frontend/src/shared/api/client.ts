import { ofetch } from 'ofetch'
import { token } from '@/shared/auth'

/**
 * Management API of the gateway. A request carries the stored token unless it names its own; a rejected token
 * is forgotten.
 */
export const api = ofetch.create({
  baseURL: '/ctl/v1',
  retry: 0,
  timeout: 5000,
  onRequest({ options }) {
    if (token.value && !options.headers.has('Authorization')) {
      options.headers.set('Authorization', `Bearer ${token.value}`)
    }
  },
  onResponseError({ response }) {
    if (response.status === 401) token.value = ''
  },
})

/** HTTP status of a failed request; undefined when there was no answer. */
export const errorStatus = (error: unknown): number | undefined =>
  (error as { status?: number } | null)?.status
