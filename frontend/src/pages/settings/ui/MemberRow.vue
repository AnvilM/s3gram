<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Bot, MessageSquare } from '@/shared/icons'
import { UiBadge } from '@/shared/ui/badge'
import { IconTile } from '@/shared/ui/icon-tile'
import type { MemberView } from '../model/memberView'

defineProps<{ member: MemberView }>()
const { t } = useI18n()
</script>

<template>
  <li class="row">
    <IconTile :hue="member.kind === 'bot' ? 'violet' : 'teal'">
      <component :is="member.kind === 'bot' ? Bot : MessageSquare" class="icon icon-md" />
    </IconTile>
    <div class="main">
      <span class="t-label">{{ member.name }}</span>
      <span v-if="member.meta" class="t-meta">{{ member.meta }}</span>
      <UiBadge v-if="member.badge" :tone="member.badge.tone">{{ t(member.badge.key) }}</UiBadge>
    </div>
    <slot />
  </li>
</template>

<style scoped>
.row { display:flex; align-items:center; gap:var(--space-4); min-block-size:4.75rem; padding-block:var(--space-3); }
.row + .row { border-block-start:1px solid var(--border-subtle); }
.main { display:flex; flex:1; flex-direction:column; align-items:flex-start; min-inline-size:0; overflow-wrap:anywhere; }
</style>
