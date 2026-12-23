<script setup lang="ts">
import { ChevronDown } from '@/shared/icons'

defineProps<{
  title: string
  /** The title is a card heading of this level. */
  heading?: 'h3'
  /** No divider above. */
  plain?: boolean
}>()
</script>

<template>
  <details class="more" :class="{ plain }">
    <summary>
      <component :is="heading ?? 'span'" :class="heading ? 't-h3' : 't-label'">{{ title }}</component>
      <ChevronDown class="icon icon-md" aria-hidden="true" />
    </summary>
    <div class="content">
      <slot />
    </div>
  </details>
</template>

<style scoped>
.more { border-block-start:1px solid var(--border-subtle); }
.more summary { display:flex; align-items:center; justify-content:space-between; gap:var(--space-3);
  min-block-size:var(--control-md); cursor:pointer; list-style:none; }
.more summary::-webkit-details-marker { display:none; }
.more.plain { border-block-start:0; }
.more summary h3 { margin:0; }
.more summary .icon { transition:transform var(--dur-base) var(--ease-out); }
.more[open] summary .icon { transform:rotate(180deg); }
.content { display:flex; flex-direction:column; gap:var(--space-3); padding-block-end:var(--space-2); }
</style>
