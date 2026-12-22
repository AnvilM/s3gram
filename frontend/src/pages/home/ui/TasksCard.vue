<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Copy, Trash2, Upload, Wrench } from '@/shared/icons'
import { UiBadge } from '@/shared/ui/badge'
import { UiCard } from '@/shared/ui/card'
import { ListRow } from '@/shared/ui/list-row'
import type { Slots } from '../model/effects'
import type { StatusData } from '../model/useStatusData'

const TASKS = [
  { slot: 'copy', label: 'copying', icon: Copy, service: 'blobstore' },
  { slot: 'repair', label: 'repair', icon: Wrench, service: 'blobstore' },
  { slot: 'delete', label: 'deletion', icon: Trash2, service: 'tgpool' },
  { slot: 'write', label: 'writing', icon: Upload, service: 's3' },
] as const

const props = defineProps<{ data: StatusData; slots: Slots }>()
const { t } = useI18n()

const rows = computed(() =>
  TASKS.map((task) => {
    const slot = props.slots[task.slot]
    const idle = props.data.down[task.service] ? 'home.task.noData' : 'home.task.empty'
    return {
      key: task.slot,
      icon: task.icon,
      title: t(`home.task.${task.label}`),
      subtitle: slot?.value ?? t(idle),
      level: slot?.level,
    }
  }),
)
</script>

<template>
  <UiCard as="section">
    <h2>{{ t('home.task.title') }}</h2>
    <div>
      <ListRow
        v-for="row in rows"
        :key="row.key"
        :icon="row.icon"
        :title="row.title"
        :subtitle="row.subtitle"
      >
        <template v-if="row.level" #end>
          <UiBadge :tone="row.level">{{ t(`home.level.${row.level}`) }}</UiBadge>
        </template>
      </ListRow>
    </div>
  </UiCard>
</template>

<style scoped>
h2 { margin-block-end:var(--space-4); }
</style>
