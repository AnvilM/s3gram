<script setup lang="ts">
import { useColorMode, useTitle } from '@vueuse/core'
import { computed, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { SkipLink } from '@/shared/ui/skip-link'

const { t, locale } = useI18n()
const route = useRoute()

// Keeps data-theme in step with localStorage.theme and, in "System" mode, with the OS.
useColorMode({ attribute: 'data-theme', storageKey: 'theme' })
useTitle(computed(() => (route.path === '/login' ? `${t('login.title')} — s3gram` : 's3gram')))
watchEffect(() => {
  document.documentElement.lang = locale.value
})
</script>

<template>
  <SkipLink href="#main">{{ t('skip') }}</SkipLink>
  <RouterView />
</template>
