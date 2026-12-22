<script setup lang="ts">
import { useMutation, useQuery } from '@tanstack/vue-query'
import { computed, reactive, watch } from 'vue'
import { api, apiList, errorText } from '@/shared/api/client'
import { useBots, useChats } from '@/shared/api/pool'
import type { Members } from '@/shared/api/types'
import QueryState from '@/shared/ui/QueryState.vue'

const url = '/storage/namespaces/default'
const bots = useBots()
const chats = useChats()
// The default namespace and its warnings answer 404 until it is saved for the first time.
const orNull = <T>(request: Promise<T>) => request.catch((e) => {
  if (e.status === 404) return null
  throw e
})
const ns = useQuery({
  queryKey: ['namespace', 'default'],
  queryFn: () => orNull(api<Members>(url)),
  refetchOnWindowFocus: false,
})
const warnings = useQuery({
  queryKey: ['namespace', 'default', 'warnings'],
  queryFn: () => orNull(apiList<string>(`${url}/warnings`)),
})
const form = reactive<Members>({ upload_bot_ids: [], inbox_chat_ids: [], copy_bot_ids: [], storage_chat_ids: [] })
const keys = Object.keys(form) as (keyof Members)[]
watch(() => ns.data.value, (value) => {
  if (value) for (const key of keys) form[key] = [...(value[key] ?? [])]
}, { immediate: true })
const options = computed(() => {
  const allBots = bots.data.value ?? []
  const allChats = chats.data.value ?? []
  return {
    upload_bot_ids: allBots,
    inbox_chat_ids: allChats.filter((c) => c.type === 'inbox'),
    copy_bot_ids: allBots,
    storage_chat_ids: allChats.filter((c) => c.type === 'storage'),
  }
})
const save = useMutation({
  mutationFn: () => api<Members>(url, { method: 'PUT', body: form }),
  onSuccess: () => { ns.refetch(); warnings.refetch() },
})
const retry = () => { bots.refetch(); chats.refetch(); ns.refetch(); warnings.refetch() }
</script>
<template>
  <h1 tabindex="-1">{{ $t('namespaces') }}</h1>
  <p>{{ $t('namespaceHint') }}</p>
  <p v-for="text in warnings.data.value ?? []" :key="text" class="banner">{{ text }}</p>
  <QueryState
    :pending="bots.isPending.value || chats.isPending.value || ns.isPending.value || warnings.isPending.value"
    :error="bots.error.value || chats.error.value || ns.error.value || warnings.error.value"
    @retry="retry"
  >
    <form class="card stack" @submit.prevent="save.mutate()" @change="save.reset()">
      <fieldset v-for="key in keys" :key="key" class="field">
        <legend class="t-h3">{{ $t(`members.${key}`) }}</legend>
        <p v-if="!options[key].length" class="t-meta">{{ $t('nothingToSelect') }}</p>
        <label v-for="item in options[key]" :key="item.id" class="choice">
          <input v-model="form[key]" type="checkbox" :value="item.id">{{ item.label || item.id }}
        </label>
      </fieldset>
      <p v-if="save.error.value" class="field-msg is-error" role="alert">{{ errorText(save.error.value) ?? $t('saveError') }}</p>
      <p role="status">{{ save.isSuccess.value ? $t('saved') : '' }}</p>
      <button type="submit" class="btn btn-primary" :aria-busy="save.isPending.value" :disabled="save.isPending.value">
        <span v-if="save.isPending.value" class="spinner" />{{ $t('save') }}
      </button>
    </form>
  </QueryState>
</template>
