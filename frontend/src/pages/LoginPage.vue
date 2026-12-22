<script setup lang="ts">
import { ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, token } from '@/shared/api/client'

const { t } = useI18n()
const router = useRouter()
const value = ref('')
const message = ref('')
const busy = ref(false)
const input = useTemplateRef('input')

async function submit() {
  if (busy.value) return
  busy.value = true
  message.value = ''
  token.value = value.value.trim()
  try {
    if (!token.value) throw { status: 401 }
    await api('/pool/bots')
    await router.push('/')
  } catch (e) {
    token.value = ''
    message.value = t((e as { status?: number }).status === 401 ? 'badToken' : 'checkConnection')
    input.value?.focus()
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <form class="card stack" novalidate @submit.prevent="submit">
    <h1 tabindex="-1">{{ $t('signIn') }}</h1>
    <div class="field">
      <label for="token">{{ $t('masterToken') }}</label>
      <input id="token" ref="input" v-model="value" class="input" type="password" autocomplete="current-password" :aria-invalid="!!message" aria-describedby="token-msg">
      <p id="token-msg" class="field-msg is-error" role="alert">{{ message }}</p>
    </div>
    <button type="submit" class="btn btn-primary btn-block" :aria-busy="busy"><span v-if="busy" class="spinner" />{{ $t('enter') }}</button>
  </form>
</template>
