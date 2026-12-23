<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { UiButton } from '@/shared/ui/button'
import { UiDialog } from '@/shared/ui/dialog'
import { FieldMessage } from '@/shared/ui/text-field'
import type { Problem } from '../model/failure'
import DialogActions from './DialogActions.vue'

defineProps<{ title: string; submitLabel: string; busy: boolean; problem?: Problem }>()
const emit = defineEmits<{ close: []; submit: [] }>()
const { t } = useI18n()
</script>

<template>
  <UiDialog
    :open="true"
    :title="title"
    :close-label="t('pool.entity.close')"
    :busy="busy"
    @update:open="(open) => !open && emit('close')"
  >
    <form class="form" novalidate @submit.prevent="emit('submit')">
      <slot />
      <FieldMessage
        v-if="problem"
        role="alert"
        :error="t(`pool.form.${problem.key}`, problem.params ?? {})"
      />
      <DialogActions>
        <UiButton variant="ghost" @click="!busy && emit('close')">{{ t('pool.form.cancel') }}</UiButton>
        <UiButton type="submit" variant="primary" :loading="busy" :loading-label="submitLabel">
          {{ submitLabel }}
        </UiButton>
      </DialogActions>
    </form>
    <slot name="toast" />
  </UiDialog>
</template>

<style scoped>
.form { display:flex; flex-direction:column; gap:var(--space-5); }
</style>
