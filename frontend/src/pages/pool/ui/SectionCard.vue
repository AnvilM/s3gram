<script setup lang="ts">
import { UiCard } from '@/shared/ui/card'

defineProps<{ title: string; hint?: string }>()
</script>

<template>
  <UiCard as="section" class="group">
    <div>
      <h2 class="t-h3">{{ title }}</h2>
      <p v-if="hint" class="t-meta">{{ hint }}</p>
    </div>
    <slot />
  </UiCard>
</template>

<style scoped>
.group { display:flex; flex-direction:column; gap:var(--space-4); }
.group :deep(ul) { list-style:none; margin:0; padding:0; }
</style>
