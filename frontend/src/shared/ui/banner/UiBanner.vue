<script setup lang="ts">
import { type Severity, severityIcon } from '@/shared/ui/badge'

const { tone } = defineProps<{ tone: Exclude<Severity, 'info'> }>()
</script>

<template>
  <div class="banner" :class="`is-${tone}`" :role="tone === 'error' ? 'alert' : 'status'">
    <component :is="severityIcon[tone]" class="icon" aria-hidden="true" />
    <span class="text"><slot /></span>
    <slot name="action" />
  </div>
</template>

<style scoped>
.banner { display:grid; grid-template-columns:auto 1fr auto; align-items:center; gap:var(--space-3);
  padding:var(--space-4); border-radius:var(--radius-lg); }
.text { min-inline-size:0; overflow-wrap:anywhere; }
.is-success { background:var(--success-bg); color:var(--success-fg); }
.is-warning { background:var(--warning-bg); color:var(--warning-fg); }
.is-error { background:var(--error-bg); color:var(--error-fg); }
@media (max-width:639px) {
  .banner { grid-template-columns:auto 1fr; }
  .banner :deep(.btn) { grid-column:1 / -1; }
}
</style>
