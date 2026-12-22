import { useQuery } from '@tanstack/vue-query'
import { apiList } from './client'
import type { Bot, Chat } from './types'

export const useBots = () => useQuery({ queryKey: ['pool', 'bots'], queryFn: () => apiList<Bot>('/pool/bots') })
export const useChats = () => useQuery({ queryKey: ['pool', 'chats'], queryFn: () => apiList<Chat>('/pool/chats') })
export const usePoolWarnings = () => useQuery({ queryKey: ['pool', 'warnings'], queryFn: () => apiList<string>('/pool/warnings') })
