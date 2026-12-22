<script setup lang="ts">
import { useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { UiBanner } from '@/shared/ui/banner'
import { UiButton } from '@/shared/ui/button'
import { UiCard } from '@/shared/ui/card'
import { PasswordField } from '@/shared/ui/password-field'
import { useLoginForm } from '../model/useLoginForm'
import ServerDownBanner from './ServerDownBanner.vue'

const { t } = useI18n()
const field = useTemplateRef('field')
const { value, error, serverDown, isPending, isSuccess, submit, retry, validateOnBlur } =
  useLoginForm(() => field.value?.focus())

/** Leaving the input for another control of the form is not leaving the field. */
function onBlur(event: FocusEvent) {
  const next = event.relatedTarget as Node | null
  const form = (event.target as HTMLInputElement).form
  if (next && !form?.contains(next)) validateOnBlur()
}
</script>

<template>
  <UiCard as="form" class="stack" novalidate @submit.prevent="submit">
    <h1>{{ t('login.title') }}</h1>
    <UiBanner v-if="isSuccess" tone="success">{{ t('login.success') }}</UiBanner>
    <template v-else>
      <ServerDownBanner v-if="serverDown" @retry="retry" />
      <PasswordField
        ref="field"
        v-model="value"
        :label="t('login.token')"
        :show-label="t('login.show')"
        :hide-label="t('login.hide')"
        :hint="t('login.hint')"
        :error="error && t(`login.${error}`)"
        :placeholder="t('login.placeholder')"
        :readonly="isPending"
        autocomplete="current-password"
        autocapitalize="off"
        spellcheck="false"
        @blur="onBlur"
      />
      <UiButton
        type="submit"
        variant="primary"
        size="lg"
        block
        :loading="isPending"
        :loading-label="t('login.submitting')"
      >
        {{ t('login.submit') }}
      </UiButton>
    </template>
  </UiCard>
</template>
