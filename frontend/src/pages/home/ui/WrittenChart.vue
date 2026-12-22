<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { UiCard } from '@/shared/ui/card'
import type { Slots } from '../model/effects'
import type { StatusData } from '../model/useStatusData'

const DAYS = 7
const DAY_MS = 86_400_000
const GB = 1024 ** 3

const props = defineProps<{ data: StatusData; slots: Slots; now: number }>()
const { t, locale } = useI18n()

/** Without an answer the chart still shows its week. */
const emptyWeek = () =>
  Array.from({ length: DAYS }, (_, index) => ({
    ts: new Date(props.now - (DAYS - 1 - index) * DAY_MS).toISOString(),
    value: 0,
  }))

const columns = computed(() => {
  const unknown = props.slots.chart?.value
  const points = props.data.history ?? emptyWeek()
  const largest = Math.max(0, ...points.map((point) => point.value))
  const gigabytes = new Intl.NumberFormat(locale.value, {
    minimumFractionDigits: 1,
    maximumFractionDigits: 1,
  })
  const weekday = new Intl.DateTimeFormat(locale.value, { weekday: 'short', timeZone: 'UTC' })
  return points.map((point) => {
    const value = unknown ? 0 : point.value
    return {
      key: point.ts,
      day: weekday.format(new Date(point.ts)),
      label: value ? gigabytes.format(value / GB) : (unknown ?? '—'),
      share: value && largest ? value / largest : 0,
    }
  })
})

const summary = computed(() =>
  t('home.chart.label', {
    values: columns.value.map((column) => `${column.day} ${column.label}`).join('; '),
  }),
)
</script>

<template>
  <UiCard as="section">
    <h2>{{ t('home.chart.title') }}</h2>
    <div class="bars" role="img" :aria-label="summary">
      <div v-for="column in columns" :key="column.key" class="column">
        <div class="track">
          <span class="t-meta">{{ column.label }}</span>
          <!-- The label and the gap above the bar take 2rem of the track. -->
          <i class="bar" :style="{ blockSize: `calc((100% - 2rem) * ${column.share})` }" />
        </div>
        <span class="t-meta">{{ column.day }}</span>
      </div>
    </div>
  </UiCard>
</template>

<style scoped>
h2 { margin-block-end:var(--space-4); }
.bars { display:flex; gap:var(--space-3); block-size:240px; margin-block-start:var(--space-5);
  font-variant-numeric:tabular-nums; }
.column { flex:1; min-inline-size:0; display:flex; flex-direction:column; align-items:center; gap:var(--space-2); }
.track { flex:1; min-block-size:0; inline-size:100%; display:flex; flex-direction:column;
  justify-content:flex-end; align-items:center; gap:var(--space-2); }
.bar { flex:none; inline-size:100%; max-inline-size:44px; background:var(--chart-1);
  border-radius:var(--radius-sm) var(--radius-sm) 4px 4px; }
@media (max-width:639px) { .bars { gap:var(--space-1); } }
</style>
