import { ofetch } from 'ofetch'

/** Management API of the gateway. */
export const api = ofetch.create({ baseURL: '/ctl/v1', retry: 0, timeout: 5000 })

/** HTTP status of a failed request; undefined when there was no answer. */
export const errorStatus = (error: unknown): number | undefined =>
  (error as { status?: number } | null)?.status
