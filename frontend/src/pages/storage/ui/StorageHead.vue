<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { time } from '@/shared/lib/format'

defineProps<{
  /** The sentence and the data time belong to the page with data. */
  full: boolean
  updatedAt: number
}>()
const { t } = useI18n()
</script>

<template>
  <div class="head">
    <div>
      <h1 tabindex="-1">{{ t('storage.title') }}</h1>
      <p v-if="full" class="lead">{{ t('storage.lead') }}</p>
    </div>
    <p v-if="full && updatedAt" class="t-meta">
      {{ t('storage.updated', { time: time(updatedAt) }) }}
    </p>
  </div>
</template>

<style scoped>
.head { display:flex; flex-wrap:wrap; justify-content:space-between; align-items:center; gap:var(--space-4); }
.lead { color:var(--text-secondary); max-inline-size:68ch; }
</style>
