import { useSessionStorage } from '@vueuse/core'

/** Master token; kept only until the tab is closed. */
export const token = useSessionStorage('master-token', '')
