<script setup lang="ts">
import { useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { PasswordField } from '@/shared/ui/password-field'
import { TextField } from '@/shared/ui/text-field'
import type { PoolActions } from '../model/usePoolActions'
import { useTokenForm } from '../model/useTokenForm'
import FormDialog from './FormDialog.vue'

const props = defineProps<{ actions: PoolActions }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()

const tokenInput = useTemplateRef('tokenInput')
const labelInput = useTemplateRef('labelInput')
const { token, label, submit, busy, problem } = useTokenForm(props.actions, (name) =>
  (name === 'label' ? labelInput : tokenInput).value?.focus(),
)
const { value: tokenValue, error: tokenError } = token
const { value: labelValue, error: labelError } = label
</script>

<template>
  <FormDialog
    :title="t('pool.addBot')"
    :submit-label="t('pool.addBot')"
    :busy="busy"
    :problem="problem"
    @close="emit('close')"
    @submit="submit"
  >
    <p>{{ t('pool.form.addBotText') }}</p>
    <PasswordField
      ref="tokenInput"
      v-model="tokenValue"
      :label="t('pool.form.token')"
      :show-label="t('pool.form.showToken')"
      :hide-label="t('pool.form.hideToken')"
      :hint="t('pool.form.tokenHint')"
      :error="tokenError && t(`pool.form.${tokenError}`)"
      placeholder="123456789:AA…"
      autocomplete="off"
      autocapitalize="off"
      spellcheck="false"
      @blur="token.check()"
    />
    <TextField
      ref="labelInput"
      v-model="labelValue"
      :label="t('pool.form.label')"
      :hint="t('pool.form.labelOptional')"
      :error="labelError && t(`pool.form.${labelError}`)"
      autocomplete="off"
      @blur="label.check()"
    />
    <template #toast><slot /></template>
  </FormDialog>
</template>
