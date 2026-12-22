import { useSessionStorage } from '@vueuse/core'
import { ofetch } from 'ofetch'

/** Master token; kept only until the tab is closed. */
export const token = useSessionStorage('master-token', '')

export const api = ofetch.create({
  baseURL: '/ctl/v1',
  retry: 0,
  onRequest({ options }) {
    options.headers.set('Authorization', `Bearer ${token.value}`)
  },
  onResponseError({ response }) {
    if (response.status === 401) {
      token.value = ''
      if (location.pathname !== '/login') location.assign('/login')
    }
  },
})

/** Items of a list route. */
export const apiList = <T>(url: string) => api<{ items: T[] }>(url).then((r) => r.items)

/** Message of the service error body, if there is one. */
export const errorText = (e: unknown): string | undefined =>
  (e as { data?: { error?: { message?: string } } } | null)?.data?.error?.message
