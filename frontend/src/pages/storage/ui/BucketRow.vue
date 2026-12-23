<script setup lang="ts">
import { Archive } from '@/shared/icons'
import { ListRow } from '@/shared/ui/list-row'
import { UiMeter } from '@/shared/ui/meter'
import type { BucketView } from '../model/view'

defineProps<{ bucket: BucketView }>()
</script>

<template>
  <ListRow :icon="Archive" :title="bucket.name" :subtitle="bucket.subtitle">
    <UiMeter class="share" :value="bucket.bytes" :max="bucket.total" :label="bucket.meterLabel" />
    <template #end>
      <span class="num">{{ bucket.size }}</span>
    </template>
  </ListRow>
</template>

<style scoped>
.share { margin-block-start:var(--space-2); }
.num { font-weight:500; font-variant-numeric:tabular-nums; white-space:nowrap; }
</style>
