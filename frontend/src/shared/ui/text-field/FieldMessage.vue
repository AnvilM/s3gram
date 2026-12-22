<script setup lang="ts">
import { CircleAlert } from '@/shared/icons'

defineProps<{ error?: string; hint?: string }>()
</script>

<template>
  <p class="field-msg" :class="{ 'is-error': error }" aria-live="polite">
    <CircleAlert v-if="error" class="icon" aria-hidden="true" />
    <span>{{ error || hint }}</span>
  </p>
</template>

<style scoped>
.field-msg { display:flex; gap:var(--space-2); align-items:center;
  font-size:var(--text-meta); color:var(--text-secondary); }
.field-msg.is-error { color:var(--error-fg); }
</style>
