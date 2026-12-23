<script setup lang="ts">
import { useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { PasswordField } from '@/shared/ui/password-field'
import type { PoolActions } from '../model/usePoolActions'
import { useTokenForm } from '../model/useTokenForm'
import FormDialog from './FormDialog.vue'

const props = defineProps<{ id: number; actions: PoolActions }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()

const input = useTemplateRef('input')
const { token, submit, busy, problem } = useTokenForm(
  props.actions,
  () => input.value?.focus(),
  props.id,
)
const { value, error } = token
</script>

<template>
  <FormDialog
    :title="t('pool.form.replaceTitle')"
    :submit-label="t('pool.form.save')"
    :busy="busy"
    :problem="problem"
    @close="emit('close')"
    @submit="submit"
  >
    <p>{{ t('pool.form.replaceText') }}</p>
    <PasswordField
      ref="input"
      v-model="value"
      :label="t('pool.form.newToken')"
      :show-label="t('pool.form.showToken')"
      :hide-label="t('pool.form.hideToken')"
      :hint="t('pool.form.tokenHint')"
      :error="error && t(`pool.form.${error}`)"
      placeholder="123456789:AA…"
      autocomplete="off"
      autocapitalize="off"
      spellcheck="false"
      @blur="token.check()"
    />
    <template #toast><slot /></template>
  </FormDialog>
</template>
