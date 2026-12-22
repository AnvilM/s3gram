<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { UiCard } from '@/shared/ui/card'
import type { MemberView } from '../model/memberView'
import MemberRow from './MemberRow.vue'

defineProps<{ rows: MemberView[] }>()
const { t } = useI18n()
</script>

<template>
  <UiCard as="section" class="unassigned">
    <h3>{{ t('settings.unassigned.title') }}</h3>
    <p class="t-meta">{{ t('settings.unassigned.text') }}</p>
    <ul class="list">
      <MemberRow v-for="member in rows" :key="member.id" :member="member" />
    </ul>
  </UiCard>
</template>

<style scoped>
.unassigned { display:flex; flex-direction:column; gap:var(--space-3); }
.list { list-style:none; margin:0; padding:0; }
</style>
