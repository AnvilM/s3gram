<script setup lang="ts">
import type { Component } from 'vue'
import { RouterLink } from 'vue-router'

// A link when it has a destination, otherwise a button.
defineProps<{ icon: Component; label: string; collapsed: boolean; to?: string }>()
</script>

<template>
  <component
    :is="to ? RouterLink : 'button'"
    :to="to"
    :type="to ? undefined : 'button'"
    class="item"
    :class="{ 'is-collapsed': collapsed }"
    :title="collapsed ? label : undefined"
  >
    <component :is="icon" class="icon icon-md" aria-hidden="true" />
    <span class="label">{{ label }}</span>
    <slot />
  </component>
</template>

<style scoped>
.item { display:flex; align-items:center; gap:var(--space-3); min-block-size:3rem; min-inline-size:0;
  padding:0 .875rem; border:1px solid transparent; border-radius:var(--radius-md); background:none;
  color:var(--text-secondary); font-size:var(--text-label); font-weight:500; line-height:1.4;
  text-decoration:none; white-space:nowrap; cursor:pointer; }
@media (hover:hover) { .item:hover { background:var(--bg-hover); } }
.item[aria-current], .item[aria-pressed="true"] { background:var(--bg-subtle); color:var(--text-primary); }
@media (min-width:640px) {
  .item.is-collapsed { justify-content:center; padding:0; }
  .item.is-collapsed .label { display:none; }
  .item.is-collapsed[aria-pressed="true"] { border-color:var(--border-control); }
}
@media (max-width:639px) {
  .item { flex:1; flex-direction:column; justify-content:center; gap:.125rem;
    min-block-size:3.5rem; padding:0; }
  .label { font-size:var(--text-meta); }
}
</style>
