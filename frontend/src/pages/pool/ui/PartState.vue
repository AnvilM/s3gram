<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw } from '@/shared/icons'
import { useDelayedFlag } from '@/shared/lib/delayed'
import { UiButton } from '@/shared/ui/button'
import { UiSkeleton } from '@/shared/ui/skeleton'
import type { Part } from '../model/part'

/** Shows its content once every part has data. */
const props = defineProps<{ parts: Part[] }>()
const { t } = useI18n()

const missing = computed(() => props.parts.filter((part) => part.data.value === undefined))
const failed = computed(() => missing.value.some((part) => part.error.value))
const showSkeleton = useDelayedFlag(() => missing.value.length > 0 && !failed.value, 200)

function retry() {
  for (const part of missing.value) part.refetch()
}
</script>

<template>
  <slot v-if="!missing.length" />
  <div v-else-if="failed" class="failed">
    <p>{{ t('pool.partError') }}</p>
    <UiButton @click="retry">
      <RefreshCw class="icon" aria-hidden="true" />
      {{ t('pool.error.retry') }}
    </UiButton>
  </div>
  <UiSkeleton v-else-if="showSkeleton" />
</template>

<style scoped>
.failed { display:flex; flex-direction:column; align-items:flex-start; gap:var(--space-3); }
</style>
