<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Packing } from '@/entities/storage'
import { UiCard } from '@/shared/ui/card'
import { UiDisclosure } from '@/shared/ui/disclosure'
import { UiMeter } from '@/shared/ui/meter'
import { packingView } from '../model/view'

const props = defineProps<{ packing: Packing }>()
const { t } = useI18n()

const view = computed(() => packingView(props.packing))
const figures = computed(() => [
  { label: t('storage.packing.files'), value: view.value.packs },
  { label: t('storage.packing.parts'), value: view.value.chunks },
  { label: t('storage.packing.useful'), value: view.value.useful },
])
</script>

<template>
  <UiCard as="section">
    <UiDisclosure plain heading="h3" :title="t('storage.packing.title')">
      <div>
        <p>{{ t('storage.packing.text') }}</p>
        <dl>
          <div v-for="figure in figures" :key="figure.label">
            <dt class="t-meta">{{ figure.label }}</dt>
            <dd>{{ figure.value }}</dd>
          </div>
        </dl>
        <UiMeter
          :value="view.share"
          :max="100"
          :label="t('storage.packing.meter', { share: view.share })"
        />
      </div>
    </UiDisclosure>
  </UiCard>
</template>

<style scoped>
dl { display:flex; flex-wrap:wrap; gap:var(--space-4) var(--space-7); margin:0; margin-block:var(--space-5); }
dl div { display:flex; flex-direction:column; }
dd { margin:0; font-size:var(--text-h3); font-weight:600; font-variant-numeric:tabular-nums; }
</style>
