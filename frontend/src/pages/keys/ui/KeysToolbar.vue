<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Plus } from '@/shared/icons'
import { UiButton } from '@/shared/ui/button'
import { UiChip } from '@/shared/ui/chip'
import { SearchField } from '@/shared/ui/search-field'
import type { StatusFilter } from '../model/filter'

const filter = defineModel<StatusFilter>('filter', { required: true })
const query = defineModel<string>('query', { required: true })
defineEmits<{ create: [] }>()
const { t } = useI18n()

const FILTERS: StatusFilter[] = ['all', 'active', 'disabled']
</script>

<template>
  <div class="toolbar">
    <div class="bar">
      <div class="chips" role="group" :aria-label="t('keys.filter.label')">
        <UiChip v-for="value in FILTERS" :key="value" :pressed="filter === value" @click="filter = value">
          {{ t(`keys.filter.${value}`) }}
        </UiChip>
      </div>
      <UiButton class="create" variant="primary" @click="$emit('create')">
        <Plus class="icon" aria-hidden="true" />
        {{ t('keys.create') }}
      </UiButton>
    </div>
    <SearchField
      v-model="query"
      :label="t('keys.search.label')"
      :placeholder="t('keys.search.placeholder')"
    />
  </div>
</template>

<style scoped>
.toolbar { display:flex; flex-direction:column; gap:var(--space-4); }
.bar { display:flex; flex-wrap:wrap; align-items:center; justify-content:space-between; gap:var(--space-4); }
.chips { display:flex; flex-wrap:wrap; gap:var(--space-2); }
@media (max-width:639px) {
  /* The padding keeps the focus outline inside the scrolling box. */
  .chips { inline-size:100%; flex-wrap:nowrap; gap:var(--space-1); overflow-x:auto;
    padding:var(--space-2); margin:calc(-1 * var(--space-2)); }
  .chips > * { flex:none; }
  .create { inline-size:100%; }
}
</style>
