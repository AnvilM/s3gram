import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { PoolDialog, Target } from './usePoolDialogs'

export const SECTIONS = ['bots', 'chats', 'deletes', 'load'] as const

export type Section = (typeof SECTIONS)[number]

/** A hash that opens a dialog over its section. */
export function dialogOfHash(hash: string): { section: Section; dialog: PoolDialog } | undefined {
  if (hash === '#failed') return { section: 'deletes', dialog: { kind: 'tasks', state: 'failed' } }
  const entity = /^#(bot|chat)-(-?\d+)$/.exec(hash)
  if (entity) {
    const target = entity[1] as Target
    const dialog: PoolDialog = { kind: 'entity', target, id: Number(entity[2]) }
    return { section: `${target}s`, dialog }
  }
  const token = /^#token-(\d+)$/.exec(hash)
  if (token) {
    return { section: 'bots', dialog: { kind: 'token', target: 'bot', id: Number(token[1]) } }
  }
  return undefined
}

export function sectionOfHash(hash: string): Section {
  const link = dialogOfHash(hash)
  if (link) return link.section
  const name = hash.slice(1)
  return SECTIONS.find((section) => section === name) ?? 'bots'
}

/** The section shown, held in the URL hash. */
export function useHashSection() {
  const route = useRoute()
  const router = useRouter()
  return computed<Section>({
    get: () => sectionOfHash(route.hash),
    set: (section) => {
      router.replace({ hash: `#${section}` })
    },
  })
}
