<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { DeleteCount } from '@/entities/pool'
import { duration, number } from '@/shared/lib/format'
import { UiBadge } from '@/shared/ui/badge'
import { UiButton } from '@/shared/ui/button'
import type { DeleteError, DeleteQueue, DeleteState } from '../api/types'
import { reasonCounts } from '../model/deletes'
import type { Part } from '../model/part'
import FigureRow from './FigureRow.vue'
import PartState from './PartState.vue'
import SectionCard from './SectionCard.vue'

const props = defineProps<{
  counts: Part<DeleteCount[]>
  errors: Part<DeleteError[]>
  queue: Part<DeleteQueue>
}>()
defineEmits<{ show: [state: DeleteState] }>()
const { t } = useI18n()

const STATES: DeleteState[] = ['pending', 'parked', 'failed']

const countOf = (state: DeleteState) =>
  props.counts.data.value?.find((item) => item.state === state)?.count ?? 0

const hint = computed(() => {
  const age = props.queue.data.value?.oldest_age_seconds
  const text = t('pool.deletes.hint')
  return age == null ? text : `${text} ${t('pool.deletes.oldest', { age: duration(age) })}`
})

const rows = computed(() =>
  STATES.map((state) => ({
    state,
    count: countOf(state),
    clickable: state !== 'failed' && countOf(state) > 0,
  })),
)
const reasons = computed(() => reasonCounts(props.errors.data.value ?? []))
</script>

<template>
  <SectionCard :title="t('pool.deletes.title')" :hint="hint">
    <PartState :parts="[counts]">
      <ul>
        <FigureRow
          v-for="row in rows"
          :key="row.state"
          :title="t(`pool.deletes.${row.state}`)"
          :meta="t(`pool.deletes.${row.state}Hint`)"
          :clickable="row.clickable"
          aligned
          @open="$emit('show', row.state)"
        >
          <UiBadge v-if="row.state === 'failed' && row.count > 0" tone="error">
            {{ number(row.count) }}
          </UiBadge>
          <template v-else>{{ number(row.count) }}</template>
        </FigureRow>
      </ul>
    </PartState>
  </SectionCard>
  <SectionCard v-if="countOf('failed') > 0" :title="t('pool.deletes.reasons')">
    <PartState :parts="[errors]">
      <ul v-if="reasons.length">
        <FigureRow
          v-for="item in reasons"
          :key="item.reason ?? item.text"
          :title="item.reason ? t(`pool.deletes.${item.reason}`) : item.text"
        >
          {{ number(item.count) }}
        </FigureRow>
      </ul>
    </PartState>
    <div>
      <UiButton @click="$emit('show', 'failed')">{{ t('pool.deletes.show') }}</UiButton>
    </div>
  </SectionCard>
</template>
