<script setup lang="ts">
import type { Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronRight } from '@/shared/icons'
import { UiBadge } from '@/shared/ui/badge'
import { IconTile } from '@/shared/ui/icon-tile'
import type { BadgeView } from '../model/entityView'

defineProps<{
  icon: Component
  hue: 'violet' | 'teal'
  title: string
  meta: string
  badge?: BadgeView
}>()
defineEmits<{ open: [] }>()
const { t } = useI18n()
</script>

<template>
  <li class="row">
    <button type="button" class="row-button" @click="$emit('open')">
      <IconTile :hue="hue"><component :is="icon" class="icon icon-md" /></IconTile>
      <span class="row-main">
        <span class="row-title">{{ title }}</span>
        <span class="t-meta">{{ meta }}</span>
      </span>
      <UiBadge v-if="badge" class="state" :tone="badge.tone">{{ t(`pool.badge.${badge.key}`) }}</UiBadge>
      <ChevronRight class="icon chevron" aria-hidden="true" />
    </button>
  </li>
</template>

<style scoped>
.row { display:flex; align-items:center; min-block-size:4.75rem; padding-block:var(--space-2); }
.row + .row { border-block-start:1px solid var(--border-subtle); }
.row-button { display:grid; grid-template-columns:auto minmax(0,1fr) auto auto; flex:1; align-items:center;
  column-gap:var(--space-4); row-gap:var(--space-2); min-inline-size:0; min-block-size:4.25rem; padding:0;
  border:0; background:none; text-align:start; cursor:pointer; }
.row-main { display:block; grid-column:2; min-inline-size:0; line-height:1.4; overflow-wrap:anywhere; }
.row-main span { display:block; line-height:1.4; }
.row-title { font-weight:500; }
.state { grid-column:3; }
.chevron { grid-column:4; grid-row:1; color:var(--text-tertiary); }
@media (hover:hover) { .row-button:hover .row-title { text-decoration:underline; text-underline-offset:.2em; } }
@media (max-width:639px) {
  .row-button { grid-template-columns:auto minmax(0,1fr) auto; }
  .state { grid-column:2; grid-row:2; justify-self:start; }
  .chevron { grid-column:3; }
}
</style>
