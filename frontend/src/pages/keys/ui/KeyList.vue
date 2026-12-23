<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { AccessKey } from '@/entities/access-key'
import { KeyRound } from '@/shared/icons'
import { UiBadge } from '@/shared/ui/badge'
import { UiCard } from '@/shared/ui/card'
import { RowButton } from '@/shared/ui/list-row'

defineProps<{ keys: AccessKey[] }>()
defineEmits<{ open: [id: string] }>()
const { t } = useI18n()

function meta(key: AccessKey) {
  const mode = t(key.mode === 'read-only' ? 'keys.mode.readOnly' : 'keys.mode.readWrite')
  return `${mode} · ${key.all_buckets ? t('keys.allBuckets') : key.buckets.join(', ')}`
}
</script>

<template>
  <UiCard class="list">
    <ul>
      <RowButton
        v-for="key in keys"
        :key="key.access_key_id"
        :icon="KeyRound"
        hue="pink"
        :title="key.name"
        :meta="meta(key)"
        @open="$emit('open', key.access_key_id)"
      >
        <template v-if="key.status === 'disabled'" #badge>
          <UiBadge>{{ t('keys.disabled') }}</UiBadge>
        </template>
      </RowButton>
    </ul>
  </UiCard>
</template>

<style scoped>
.card.list { padding:var(--space-2) var(--space-5); }
ul { list-style:none; margin:0; padding:0; }
@media (max-width:639px) { .card.list { padding:var(--space-2) var(--space-4); } }
</style>
