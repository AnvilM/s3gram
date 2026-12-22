import type { Component } from 'vue'
import { CircleAlert, CircleCheck, Info, TriangleAlert } from '@/shared/icons'

export type Severity = 'success' | 'info' | 'warning' | 'error'

export const severityIcon: Record<Severity, Component> = {
  success: CircleCheck,
  info: Info,
  warning: TriangleAlert,
  error: CircleAlert,
}
