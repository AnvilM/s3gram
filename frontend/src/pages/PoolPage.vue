<script setup lang="ts">
import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { useTemplateRef } from 'vue'
import { api, errorText } from '@/shared/api/client'
import { useBots, useChats, usePoolWarnings } from '@/shared/api/pool'
import AddDialog from '@/shared/ui/AddDialog.vue'
import MemberList from '@/shared/ui/MemberList.vue'
import QueryState from '@/shared/ui/QueryState.vue'

const bots = useBots()
const chats = useChats()
const warnings = usePoolWarnings()
const bot = useTemplateRef('bot')
const chat = useTemplateRef('chat')
const client = useQueryClient()
const check = useMutation({
  mutationFn: () => api('/pool/check', { method: 'POST', body: {} }),
  onSuccess: () => client.invalidateQueries({ queryKey: ['pool'] }),
})
const retry = () => { bots.refetch(); chats.refetch(); warnings.refetch() }
</script>
<template>
  <h1 tabindex="-1">{{ $t('pool') }}</h1>
  <div class="actions">
    <button type="button" class="btn btn-primary" @click="bot?.open()">{{ $t('add.bots') }}</button>
    <button type="button" class="btn btn-secondary" @click="chat?.open()">{{ $t('add.chats') }}</button>
    <button type="button" class="btn btn-ghost" :aria-busy="check.isPending.value" :disabled="check.isPending.value" @click="check.mutate()">
      <span v-if="check.isPending.value" class="spinner" />{{ $t('checkLinks') }}
    </button>
  </div>
  <p v-if="check.error.value" class="banner" role="alert">{{ errorText(check.error.value) ?? $t('checkConnection') }}</p>
  <p v-for="text in warnings.data.value ?? []" :key="text" class="banner">{{ text }}</p>
  <QueryState
    :pending="bots.isPending.value || chats.isPending.value || warnings.isPending.value"
    :error="bots.error.value || chats.error.value || warnings.error.value"
    @retry="retry"
  >
    <MemberList :title="$t('bots')" :empty="$t('noBots')" :items="bots.data.value ?? []" />
    <MemberList :title="$t('chats')" :empty="$t('noChats')" :items="chats.data.value ?? []" />
  </QueryState>
  <AddDialog ref="bot" kind="bots" />
  <AddDialog ref="chat" kind="chats" />
</template>
