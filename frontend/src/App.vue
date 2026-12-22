<script setup lang="ts">
import { useQueryClient } from '@tanstack/vue-query'
import { useColorMode } from '@vueuse/core'
import { nextTick, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { token } from './shared/api/client'

const { locale } = useI18n()
const route = useRoute()
const router = useRouter()
const client = useQueryClient()
const theme = useColorMode({ attribute: 'data-theme', storageKey: 'theme' }).store
watchEffect(() => {
  document.documentElement.lang = locale.value
  localStorage.setItem('locale', locale.value)
})
router.afterEach((_to, from) => {
  if (from.matched.length) nextTick(() => setTimeout(() => document.querySelector('h1')?.focus()))
})
function signOut() {
  token.value = ''
  client.clear()
  router.push('/login')
}
</script>
<template>
  <a class="skip" href="#main">{{ $t('skip') }}</a>
  <header v-if="route.path !== '/login'" class="header">
    <nav>
      <RouterLink class="btn btn-ghost" to="/">{{ $t('pool') }}</RouterLink>
      <RouterLink class="btn btn-ghost" to="/namespaces">{{ $t('namespaces') }}</RouterLink>
    </nav>
    <button type="button" class="btn btn-ghost" @click="signOut">{{ $t('signOut') }}</button>
  </header>
  <main id="main" class="container page" :class="{ 'is-narrow': route.path !== '/' }"><RouterView /></main>
  <footer class="container footer">
    <select v-model="theme" class="input" :aria-label="$t('theme')">
      <option value="auto">{{ $t('system') }}</option>
      <option value="light">{{ $t('light') }}</option>
      <option value="dark">{{ $t('dark') }}</option>
    </select>
    <select v-model="locale" class="input" aria-label="Язык / Language">
      <option value="ru">Русский</option>
      <option value="en">English</option>
    </select>
  </footer>
</template>
