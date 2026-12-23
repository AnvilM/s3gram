<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { counted } from '@/shared/i18n'
import { Archive } from '@/shared/icons'
import { bytes } from '@/shared/lib/format'
import { UiBadge } from '@/shared/ui/badge'
import { UiCard } from '@/shared/ui/card'
import { ListRow } from '@/shared/ui/list-row'
import type { Slots } from '../model/effects'
import type { StatusData } from '../model/useStatusData'

const SHOWN = 5

const props = defineProps<{ data: StatusData; slots: Slots }>()
const { t } = useI18n()

const rows = computed(() => {
  const stale = props.slots.buckets?.value
  return [...(props.data.buckets ?? [])]
    .sort((a, b) => Number(b.damaged_objects > 0) - Number(a.damaged_objects > 0) || b.bytes - a.bytes)
    .slice(0, SHOWN)
    .map((bucket) => ({
      name: bucket.bucket,
      subtitle: stale ?? `${counted('objects', bucket.objects)}, ${bytes(bucket.bytes)}`,
      damaged: !stale && bucket.damaged_objects > 0,
    }))
})

/** The line of a card without rows. */
const empty = computed(() =>
  props.data.buckets && !props.data.down.s3 ? t('home.buckets.empty') : t('home.buckets.noData'),
)
</script>

<template>
  <UiCard as="section">
    <h2>{{ t('home.buckets.title') }}</h2>
    <div v-if="rows.length">
      <ListRow
        v-for="row in rows"
        :key="row.name"
        :icon="Archive"
        :title="row.name"
        :subtitle="row.subtitle"
      >
        <template v-if="row.damaged" #end>
          <UiBadge tone="error">{{ t('home.badge.hasUnavailable') }}</UiBadge>
        </template>
      </ListRow>
    </div>
    <p v-else class="t-meta">{{ empty }}</p>
  </UiCard>
</template>

<style scoped>
h2 { margin-block-end:var(--space-4); }
</style>
