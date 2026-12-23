<script setup lang="ts">
import { useTitle } from '@vueuse/core'
import { computed, nextTick, watch, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { START_LOCATION, useRoute, useRouter } from 'vue-router'
import { token } from '@/shared/auth'
import { useLocale } from '@/shared/i18n'
import { useTheme } from '@/shared/theme'
import { SkipLink } from '@/shared/ui/skip-link'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()

useLocale()
useTheme()
useTitle(computed(() => (route.meta.titleKey ? `${t(route.meta.titleKey)} — s3gram` : 's3gram')))
watchEffect(() => {
  document.documentElement.lang = locale.value
})

// The token is emptied when the gateway rejects it.
watch(token, (value) => {
  if (!value) router.replace('/login')
})

router.afterEach(async (to, from) => {
  if (from === START_LOCATION || to.path === from.path) return
  await nextTick()
  document.querySelector<HTMLElement>('h1')?.focus()
})
</script>

<template>
  <SkipLink href="#main">{{ t('skip') }}</SkipLink>
  <RouterView />
</template>
