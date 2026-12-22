<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { UiBanner } from '@/shared/ui/banner'
import { UiButton } from '@/shared/ui/button'

defineEmits<{ retry: [] }>()
const { t } = useI18n()
</script>

<template>
  <UiBanner tone="error">
    {{ t('login.serverDown') }}
    <template #action>
      <UiButton size="sm" @click="$emit('retry')">{{ t('login.retry') }}</UiButton>
    </template>
  </UiBanner>
</template>
