<script setup lang="ts">
import { useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/shared/api'
import { TextField } from '@/shared/ui/text-field'
import { labelRule, useField } from '../model/field'
import { useForm } from '../model/useForm'
import { CHANGE_TIMEOUT_MS, type PoolActions } from '../model/usePoolActions'
import type { Target } from '../model/usePoolDialogs'
import FormDialog from './FormDialog.vue'

const props = defineProps<{
  target: Target
  id: number
  /** The stored label. */
  initial: string
  actions: PoolActions
}>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()

const input = useTemplateRef('input')
const label = useField(labelRule, props.initial)
const { send, busy, problem } = useForm('rename', props.actions, { label }, () =>
  input.value?.focus(),
)
const { value, error } = label

function submit() {
  send(() =>
    api(`/pool/${props.target}s/${props.id}`, {
      method: 'PATCH',
      body: { label: value.value.trim() },
      timeout: CHANGE_TIMEOUT_MS,
    }),
  )
}
</script>

<template>
  <FormDialog
    :title="t('pool.form.renameTitle')"
    :submit-label="t('pool.form.save')"
    :busy="busy"
    :problem="problem"
    @close="emit('close')"
    @submit="submit"
  >
    <TextField
      ref="input"
      v-model="value"
      :label="t('pool.form.label')"
      :hint="t(target === 'bot' ? 'pool.form.renameBotHint' : 'pool.form.renameChatHint')"
      :error="error && t(`pool.form.${error}`)"
      autocomplete="off"
      @blur="label.check()"
    />
    <template #toast><slot /></template>
  </FormDialog>
</template>
