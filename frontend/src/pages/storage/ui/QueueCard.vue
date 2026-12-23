<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Multipart } from '@/entities/bucket'
import type { DeleteCount } from '@/entities/pool'
import type { MissingCopies, Purge, Repair } from '@/entities/storage'
import { UiCard } from '@/shared/ui/card'
import { ListRow } from '@/shared/ui/list-row'
import { queueRows } from '../model/view'

const props = defineProps<{
  missing: MissingCopies
  repair: Repair
  purge: Purge
  deleteCounts: DeleteCount[]
  multipart: Multipart
  now: number
}>()
const { t } = useI18n()

const rows = computed(() => queueRows(props, props.now))
</script>

<template>
  <UiCard as="section">
    <h2>{{ t('storage.queue.title') }}</h2>
    <div>
      <ListRow
        v-for="row in rows"
        :key="row.title"
        :icon="row.icon"
        :title="row.title"
        :subtitle="row.description"
      >
        <template #end>
          <span class="num">{{ row.value }}</span>
        </template>
      </ListRow>
    </div>
  </UiCard>
</template>

<style scoped>
h2 { margin-block-end:var(--space-3); }
.num { font-weight:500; font-variant-numeric:tabular-nums; white-space:nowrap; }
</style>
