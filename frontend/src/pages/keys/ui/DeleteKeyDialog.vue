<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { UiButton } from '@/shared/ui/button'
import { DialogActions, UiDialog } from '@/shared/ui/dialog'

defineProps<{ name: string; busy: boolean }>()
const emit = defineEmits<{ cancel: []; close: []; confirm: [] }>()
const { t } = useI18n()
</script>

<template>
  <UiDialog
    :open="true"
    role="alertdialog"
    :title="t('keys.remove.title', { name })"
    :close-label="t('keys.dialog.close')"
    :busy="busy"
    @update:open="(open) => !open && emit('close')"
  >
    <div class="body">
      <p>{{ t('keys.remove.text') }}</p>
      <DialogActions>
        <UiButton variant="ghost" @click="!busy && emit('cancel')">{{ t('keys.dialog.cancel') }}</UiButton>
        <UiButton
          variant="danger"
          :loading="busy"
          :loading-label="t('keys.remove.submit')"
          @click="emit('confirm')"
        >
          {{ t('keys.remove.submit') }}
        </UiButton>
      </DialogActions>
    </div>
    <slot />
  </UiDialog>
</template>

<style scoped>
.body { display:flex; flex-direction:column; gap:var(--space-5); overflow-wrap:anywhere; }
</style>
