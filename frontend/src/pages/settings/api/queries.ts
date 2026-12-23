import type { Placement, PlacementWarning } from '@/entities/placement'
import type { Bot, Chat, Link } from '@/entities/pool'
import { api, usePolledQuery } from '@/shared/api'

const read = <R>(name: string, queryFn: () => Promise<R>) =>
  usePolledQuery(['settings', name], queryFn, { stopOnUnavailable: true })

const list = <R>(name: string, path: string) =>
  read(name, async () => (await api<{ items: R[] }>(path)).items)

export function useSettingsQueries() {
  return {
    placement: read('placement', () => api<Placement>('/storage/placement')),
    warnings: list<PlacementWarning>('warnings', '/storage/warnings'),
    bots: list<Bot>('bots', '/pool/bots'),
    chats: list<Chat>('chats', '/pool/chats'),
    links: list<Link>('links', '/pool/links'),
  }
}
