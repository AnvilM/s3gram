<script setup lang="ts">
import { ChevronDown } from '@/shared/icons'

defineProps<{ title: string }>()
</script>

<template>
  <details class="more">
    <summary>
      <span class="t-label">{{ title }}</span>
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
.more summary .icon { transition:transform var(--dur-base) var(--ease-out); }
.more[open] summary .icon { transform:rotate(180deg); }
.content { display:flex; flex-direction:column; gap:var(--space-3); padding-block-end:var(--space-2); }
</style>
