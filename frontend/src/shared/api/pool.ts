import { useQuery } from '@tanstack/vue-query'
import { api } from './client'
import type { Pool } from './types'

export const usePool = () => useQuery({ queryKey: ['pool'], queryFn: () => api<Pool>('/pool') })
