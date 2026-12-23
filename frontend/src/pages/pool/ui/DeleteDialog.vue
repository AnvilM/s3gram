<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { UiBadge } from '@/shared/ui/badge'
import { UiButton } from '@/shared/ui/button'
import { UiDialog } from '@/shared/ui/dialog'
import type { Target } from '../model/usePoolDialogs'
import DialogActions from './DialogActions.vue'

defineProps<{
  target: Target
  name: string
  /** The placement names the entity. */
  used: boolean
  busy: boolean
}>()
const emit = defineEmits<{ close: []; confirm: [] }>()
const { t } = useI18n()
</script>

<template>
  <UiDialog
    :open="true"
    :title="t('pool.remove.title', { name })"
    :close-label="t('pool.entity.close')"
    :busy="busy"
    @update:open="(open) => !open && emit('close')"
  >
    <div class="body">
      <p>{{ t(`pool.remove.${target}Text`, { name }) }}</p>
      <div v-if="used">
        <UiBadge tone="warning">{{ t('pool.badge.inScheme') }}</UiBadge>
      </div>
      <DialogActions>
        <UiButton variant="ghost" @click="!busy && emit('close')">{{ t('pool.form.cancel') }}</UiButton>
        <UiButton
          variant="danger"
          :loading="busy"
          :loading-label="t('pool.remove.submit')"
          @click="emit('confirm')"
        >
          {{ t('pool.remove.submit') }}
        </UiButton>
      </DialogActions>
    </div>
    <slot />
  </UiDialog>
</template>

<style scoped>
.body { display:flex; flex-direction:column; gap:var(--space-5); overflow-wrap:anywhere; }
</style>
