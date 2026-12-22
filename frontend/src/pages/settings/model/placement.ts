import type { Placement } from '@/entities/placement'
import { type Role, ROLES } from './roles'

export function withMembers(placement: Placement, role: Role, ids: number[]): Placement {
  const { field } = ROLES[role]
  return { ...placement, [field]: [...new Set([...placement[field], ...ids])] }
}

export function withoutMember(placement: Placement, role: Role, id: number): Placement {
  const { field } = ROLES[role]
  return { ...placement, [field]: placement[field].filter((member) => member !== id) }
}
