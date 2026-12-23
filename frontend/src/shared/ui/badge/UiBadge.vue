<script setup lang="ts">
import { type Severity, severityIcon } from './severity'

/** Without a tone the badge is neutral and has no icon. */
defineProps<{ tone?: Severity }>()
</script>

<template>
  <span class="badge" :class="tone && `is-${tone}`">
    <component :is="severityIcon[tone]" v-if="tone" class="icon" aria-hidden="true" />
    <slot />
  </span>
</template>

<style scoped>
.badge { display:inline-flex; align-items:center; gap:.375rem; min-block-size:2rem;
  padding-inline:var(--space-3); border-radius:var(--radius-full); background:var(--bg-subtle);
  font-size:var(--text-meta); font-weight:500; white-space:nowrap; }
.is-success { background:var(--success-bg); color:var(--success-fg); }
.is-warning { background:var(--warning-bg); color:var(--warning-fg); }
.is-error { background:var(--error-bg); color:var(--error-fg); }
.is-info { background:var(--info-bg); color:var(--info-fg); }
</style>
