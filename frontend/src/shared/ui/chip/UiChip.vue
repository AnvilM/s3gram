<script setup lang="ts">
import { Check } from '@/shared/icons'

defineProps<{ pressed: boolean }>()
</script>

<template>
  <button type="button" class="chip" :aria-pressed="pressed">
    <Check v-if="pressed" class="icon" aria-hidden="true" />
    <slot />
  </button>
</template>

<style scoped>
.chip { display:inline-flex; align-items:center; gap:var(--space-2); min-block-size:var(--control-sm);
  padding-inline:var(--space-4); border:1px solid var(--border-control);
  border-radius:var(--radius-full); background:var(--bg-surface);
  font-size:var(--text-label); cursor:pointer; }
.chip[aria-pressed="true"] { background:var(--action-bg); color:var(--action-fg);
  border-color:var(--action-bg); }
</style>
