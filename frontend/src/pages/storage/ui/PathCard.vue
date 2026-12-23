<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Dedup } from '@/entities/bucket'
import type { ByteTotals } from '@/entities/storage'
import { UiCard } from '@/shared/ui/card'
import { IconTile } from '@/shared/ui/icon-tile'
import { pathStages } from '../model/view'

const props = defineProps<{ dedup: Dedup; totals: ByteTotals }>()
const { t } = useI18n()

const stages = computed(() => pathStages(props.dedup, props.totals))
</script>

<template>
  <UiCard as="section">
    <h2>{{ t('storage.path.title') }}</h2>
    <ol>
      <li v-for="stage in stages" :key="stage.label">
        <div class="label">
          <IconTile class="tile-stage">
            <component :is="stage.icon" class="icon icon-md" />
          </IconTile>
          <span class="main">
            <span class="t-label">{{ stage.label }}</span>
            <span class="t-meta">{{ stage.note }}</span>
          </span>
          <span class="size">{{ stage.size }}</span>
        </div>
        <div class="track" aria-hidden="true">
          <i :style="{ inlineSize: `${stage.width}%` }" />
        </div>
      </li>
    </ol>
  </UiCard>
</template>

<style scoped>
h2 { margin-block-end:var(--space-3); }
ol { display:flex; flex-direction:column; gap:var(--space-5); margin:0; padding:0; list-style:none; }
.label { display:flex; align-items:center; gap:var(--space-4); }
.main { flex:1; display:flex; flex-direction:column; min-inline-size:0; }
.size { font-size:var(--text-h2); font-weight:600; letter-spacing:-.025em;
  font-variant-numeric:tabular-nums; white-space:nowrap; }
.track { margin-block-start:var(--space-3); block-size:var(--space-3); overflow:hidden;
  border-radius:var(--radius-full); background:var(--bg-subtle); }
.track i { display:block; block-size:100%; border-radius:var(--radius-full); background:var(--chart-1); }
@media (max-width:639px) {
  .label .tile-stage { display:none; }
  .size { font-size:var(--text-h3); }
}
</style>
