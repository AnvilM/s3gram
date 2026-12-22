<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { Info } from '@/shared/icons'
import { StatusState } from '@/shared/ui/status-state'
import { AppShell } from '@/widgets/app-shell'

const { t } = useI18n()
const route = useRoute()
</script>

<template>
  <AppShell>
    <StatusState
      :icon="Info"
      heading="h1"
      :title="t(route.meta.titleKey)"
      :text="t('section.notBuilt')"
    />
  </AppShell>
</template>
