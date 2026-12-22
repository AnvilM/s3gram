<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw } from '@/shared/icons'
import { relative } from '@/shared/lib/format'
import { UiButton } from '@/shared/ui/button'

const FRESH_MS = 60_000

const props = defineProps<{
  /** The meta line and the check belong to the dashboard. */
  dashboard: boolean
  updatedAt: number
  now: number
  checking: boolean
}>()
defineEmits<{ check: [] }>()
const { t } = useI18n()

const updated = computed(() => {
  if (!props.updatedAt) return ''
  if (props.now - props.updatedAt < FRESH_MS) return t('home.updatedNow')
  return t('home.updated', { time: relative(props.updatedAt, props.now) })
})
</script>

<template>
  <div class="head">
    <div>
      <h1 tabindex="-1">{{ t('home.title') }}</h1>
      <p v-if="dashboard" class="t-meta">{{ updated }}</p>
    </div>
    <UiButton
      v-if="dashboard"
      :loading="checking"
      :loading-label="t('home.checkPool')"
      @click="$emit('check')"
    >
      <RefreshCw class="icon" aria-hidden="true" />
      {{ t('home.checkPool') }}
    </UiButton>
  </div>
</template>

<style scoped>
.head { display:flex; flex-wrap:wrap; align-items:center; justify-content:space-between; gap:var(--space-4); }
</style>
