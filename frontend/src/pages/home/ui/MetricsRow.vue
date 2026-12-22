<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { bytes, number } from '@/shared/lib/format'
import { UiCard } from '@/shared/ui/card'
import type { Slot, Slots } from '../model/effects'
import { plural } from '../model/text'
import type { StatusData } from '../model/useStatusData'

const props = defineProps<{ data: StatusData; slots: Slots }>()
const { t } = useI18n()

const size = (): Slot =>
  props.data.bytes
    ? {
        value: bytes(props.data.bytes.plaintext),
        note: t('home.metric.inTelegram', { size: bytes(props.data.bytes.physical) }),
      }
    : {}

const objects = (): Slot => {
  const list = props.data.buckets
  if (!list) return {}
  return {
    value: number(list.reduce((sum, bucket) => sum + bucket.objects, 0)),
    note: plural('home.metric.inBuckets', list.length),
  }
}

const copies = (): Slot => {
  const counts = props.data.copies
  const missing = props.data.missing?.groups_missing_copy
  if (!counts || missing === undefined || missing === null) return {}
  const total = counts.reduce((sum, count) => sum + count.groups, 0)
  const share = total === 0 ? 100 : Math.max(0, Math.floor((100 * (total - missing)) / total))
  return { value: `${share}%`, note: t('home.metric.allCopied') }
}

const dedup = (): Slot =>
  props.data.dedup ? { value: bytes(props.data.dedup.saved_bytes), note: t('home.metric.saved') } : {}

const metrics = computed(() =>
  (
    [
      ['data', 'size', size()],
      ['objects', 'objects', objects()],
      ['copies', 'copies', copies()],
      ['dedup', 'dedup', dedup()],
    ] as const
  ).map(([label, slot, base]) => ({
    label: t(`home.metric.${label}`),
    value: props.slots[slot]?.value ?? base.value ?? '—',
    note: props.slots[slot]?.note ?? base.note ?? t('home.metric.noData'),
  })),
)
</script>

<template>
  <div class="metrics">
    <UiCard v-for="metric in metrics" :key="metric.label" class="metric">
      <p class="t-label">{{ metric.label }}</p>
      <p class="value">{{ metric.value }}</p>
      <p class="t-meta">{{ metric.note }}</p>
    </UiCard>
  </div>
</template>

<style scoped>
.metrics { display:grid; grid-template-columns:repeat(auto-fit,minmax(200px,1fr)); gap:var(--space-5); }
.metric { min-inline-size:0; overflow-wrap:anywhere; }
.value { font-size:var(--text-h1); font-weight:600; line-height:1.25; letter-spacing:-.025em;
  font-variant-numeric:tabular-nums; }
</style>
