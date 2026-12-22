<script setup lang="ts">
import type { Component } from 'vue'
import { UiCard } from '@/shared/ui/card'

const { heading = 'h3' } = defineProps<{
  icon: Component
  title: string
  text?: string
  /** "h1" when the title names the page; it can then take focus. */
  heading?: 'h1' | 'h3'
}>()
</script>

<template>
  <UiCard class="state">
    <component :is="icon" class="icon icon-lg" aria-hidden="true" />
    <component :is="heading" class="t-h3" :tabindex="heading === 'h1' ? -1 : undefined">
      {{ title }}
    </component>
    <p v-if="text">{{ text }}</p>
    <slot />
  </UiCard>
</template>

<style scoped>
.state { display:flex; flex-direction:column; align-items:center; gap:var(--space-4); text-align:center; }
</style>
