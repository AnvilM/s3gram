<script setup lang="ts">
import { ChevronRight } from '@/shared/icons'

defineProps<{
  title: string
  meta?: string
  /** The row is a button. */
  clickable?: boolean
  /** Keeps the value in line with those of clickable rows of the same list. */
  aligned?: boolean
}>()
defineEmits<{ open: [] }>()
</script>

<template>
  <li class="row">
    <component
      :is="clickable ? 'button' : 'div'"
      :type="clickable ? 'button' : undefined"
      class="line"
      @click="clickable && $emit('open')"
    >
      <span class="row-main">
        <span class="row-title">{{ title }}</span>
        <span v-if="meta" class="t-meta">{{ meta }}</span>
      </span>
      <span class="value"><slot /></span>
      <ChevronRight v-if="clickable" class="icon chevron" aria-hidden="true" />
      <span v-else-if="aligned" class="icon" aria-hidden="true" />
    </component>
  </li>
</template>

<style scoped>
.row { display:flex; align-items:center; min-block-size:4.25rem; padding-block:var(--space-2); }
.row + .row { border-block-start:1px solid var(--border-subtle); }
.line { display:flex; flex:1; align-items:center; gap:var(--space-4); min-inline-size:0;
  min-block-size:var(--control-sm); padding:0; border:0; background:none; text-align:start; }
button.line { cursor:pointer; }
.row-main { display:block; flex:1; min-inline-size:0; overflow-wrap:anywhere; }
.row-main span { display:block; line-height:1.4; }
.row-title { font-weight:500; }
.value { font-weight:500; font-variant-numeric:tabular-nums; }
.chevron { color:var(--text-tertiary); }
@media (hover:hover) { button.line:hover .row-title { text-decoration:underline; text-underline-offset:.2em; } }
</style>
