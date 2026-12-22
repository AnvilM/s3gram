<script setup lang="ts">
import { CircleAlert, CircleCheck } from '@/shared/icons'

const { tone } = defineProps<{ tone: 'error' | 'success' }>()
</script>

<template>
  <div class="banner" :class="`is-${tone}`" :role="tone === 'error' ? 'alert' : 'status'">
    <component :is="tone === 'error' ? CircleAlert : CircleCheck" class="icon" aria-hidden="true" />
    <span><slot /></span>
    <slot name="action" />
  </div>
</template>

<style scoped>
.banner { display:grid; grid-template-columns:auto 1fr; align-items:start; gap:var(--space-3);
  padding:var(--space-4); border-radius:var(--radius-lg); }
.banner :deep(.btn) { grid-column:2; justify-self:start; }
.is-success { background:var(--success-bg); color:var(--success-fg); }
.is-error { background:var(--error-bg); color:var(--error-fg); }
</style>
