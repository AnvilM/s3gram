<script setup lang="ts">
import type { Component } from 'vue'
import { IconTile } from '@/shared/ui/icon-tile'

defineProps<{ icon: Component; title: string; subtitle: string; hue?: 'violet' | 'teal' }>()
</script>

<template>
  <div class="row">
    <IconTile :hue="hue"><component :is="icon" class="icon icon-md" /></IconTile>
    <div class="row-main">
      <p class="row-title">{{ title }}</p>
      <p class="t-meta">{{ subtitle }}</p>
      <slot />
    </div>
    <slot name="end" />
  </div>
</template>

<style scoped>
.row { display:flex; align-items:center; gap:var(--space-4); min-block-size:4.75rem;
  padding-block:var(--space-2); }
.row + .row { border-block-start:1px solid var(--border-subtle); }
.row-main { flex:1; min-inline-size:0; line-height:1.4; overflow-wrap:anywhere; }
.row-main p { line-height:1.4; }
.row-title { font-weight:500; }
@media (max-width:639px) { .row { flex-wrap:wrap; } }
</style>
