<script setup lang="ts">
import { type Severity, severityIcon } from './severity'

defineProps<{ tone: Severity }>()
</script>

<template>
  <span class="badge" :class="`is-${tone}`">
    <component :is="severityIcon[tone]" class="icon" aria-hidden="true" />
    <slot />
  </span>
</template>

<style scoped>
.badge { display:inline-flex; align-items:center; gap:.375rem; min-block-size:2rem;
  padding-inline:var(--space-3); border-radius:var(--radius-full);
  font-size:var(--text-meta); font-weight:500; white-space:nowrap; }
.is-success { background:var(--success-bg); color:var(--success-fg); }
.is-warning { background:var(--warning-bg); color:var(--warning-fg); }
.is-error { background:var(--error-bg); color:var(--error-fg); }
.is-info { background:var(--info-bg); color:var(--info-fg); }
</style>
