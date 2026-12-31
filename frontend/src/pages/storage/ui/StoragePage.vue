<script setup lang="ts">
import { useIntervalFn, useNow } from '@vueuse/core'
import { shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { Archive, RefreshCw, ServerOff } from '@/shared/icons'
import { useDelayedFlag } from '@/shared/lib/delayed'
import { UiButton } from '@/shared/ui/button'
import { UiSkeleton } from '@/shared/ui/skeleton'
import { StatusState } from '@/shared/ui/status-state'
import { AppShell } from '@/widgets/app-shell'
import { WrittenChart } from '@/widgets/written-chart'
import { useStorageData } from '../model/useStorageData'
import BucketsCard from './BucketsCard.vue'
import PackingCard from './PackingCard.vue'
import PathCard from './PathCard.vue'
import ProtectionCard from './ProtectionCard.vue'
import QueueCard from './QueueCard.vue'
import StorageHead from './StorageHead.vue'

const SKELETON_DELAY_MS = 200

const router = useRouter()
const { t } = useI18n()
const { data, mode, updatedAt, refetchAll } = useStorageData()
const now = useNow({ scheduler: (cb) => useIntervalFn(cb, 5000) })
const skeletons = useDelayedFlag(() => mode.value === 'load', SKELETON_DELAY_MS)

const retrying = shallowRef(false)
async function retry() {
  retrying.value = true
  try {
    await refetchAll()
  } finally {
    retrying.value = false
  }
}
</script>

<template>
  <AppShell>
    <div class="page">
      <StorageHead :full="mode === 'data'" :updated-at="updatedAt" />
      <div
        v-if="mode === 'load'"
        class="loading"
        aria-busy="true"
        :aria-label="t('storage.state.loading')"
      >
        <template v-if="skeletons">
          <UiSkeleton class="first" />
          <UiSkeleton class="second" />
        </template>
      </div>
      <StatusState
        v-else-if="mode === 'empty'"
        :icon="Archive"
        :title="t('storage.state.emptyTitle')"
        :text="t('storage.state.emptyText')"
      >
        <UiButton variant="primary" @click="router.push('/keys')">
          {{ t('storage.state.openKeys') }}
        </UiButton>
      </StatusState>
      <StatusState
        v-else-if="mode === 'error'"
        :icon="ServerOff"
        :title="t('storage.state.errorTitle')"
        :text="t('storage.state.errorText')"
      >
        <UiButton :loading="retrying" :loading-label="t('storage.state.retry')" @click="retry">
          <RefreshCw class="icon" aria-hidden="true" />
          {{ t('storage.state.retry') }}
        </UiButton>
      </StatusState>
      <template v-else-if="data">
        <PathCard :dedup="data.dedup" :totals="data.bytes" />
        <div class="two">
          <ProtectionCard :copies="data.copies" :chat-copies="data.chatCopies" :chats="data.chats" />
          <QueueCard
            :missing="data.missing"
            :repair="data.repair"
            :purge="data.purge"
            :delete-counts="data.deleteCounts"
            :multipart="data.multipart"
            :now="now.getTime()"
          />
        </div>
        <div class="two">
          <WrittenChart :points="data.history" :now="now.getTime()" />
          <BucketsCard :buckets="data.buckets" />
        </div>
        <PackingCard :packing="data.packing" />
      </template>
    </div>
  </AppShell>
</template>

<style scoped>
.page { display:flex; flex-direction:column; gap:var(--space-5); min-inline-size:0; }
.two { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:var(--space-5); align-items:start; }
@media (max-width:900px) { .two { grid-template-columns:minmax(0,1fr); } }
.loading { display:flex; flex-direction:column; gap:var(--space-5); }
.loading .first { block-size:9rem; border-radius:var(--radius-xl); }
.loading .second { block-size:20rem; border-radius:var(--radius-xl); }
</style>
