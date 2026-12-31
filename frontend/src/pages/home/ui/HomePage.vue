<script setup lang="ts">
import { useIntervalFn, useNow } from '@vueuse/core'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { LoaderCircle, Send, ServerOff } from '@/shared/icons'
import { UiButton } from '@/shared/ui/button'
import { UiSkeleton } from '@/shared/ui/skeleton'
import { StatusState } from '@/shared/ui/status-state'
import { UiToast } from '@/shared/ui/toast'
import { AppShell } from '@/widgets/app-shell'
import { WrittenChart } from '@/widgets/written-chart'
import { buildEffects } from '../model/effects'
import { buildNotices, type Notice } from '../model/notices'
import { pageMode } from '../model/pageMode'
import { type LinkAction, target } from '../model/target'
import { useCheckPool } from '../model/useCheckPool'
import { useStatusData } from '../model/useStatusData'
import BucketsCard from './BucketsCard.vue'
import MetricsRow from './MetricsRow.vue'
import NoticeList from './NoticeList.vue'
import PageHead from './PageHead.vue'
import PoolCard from './PoolCard.vue'
import StatusHero from './StatusHero.vue'
import TasksCard from './TasksCard.vue'

const router = useRouter()
const { t } = useI18n()
const { data, unreachable, loading, updatedAt, refetchAll } = useStatusData()
const { check, checking, toast, closeToast } = useCheckPool(refetchAll)
const mode = computed(() =>
  pageMode({ unreachable: unreachable.value, loading: loading.value, data: data.value }),
)
const now = useNow({ scheduler: (cb) => useIntervalFn(cb, 5000) })
const notices = computed(() => buildNotices(data.value, now.value.getTime()))
const slots = computed(() => buildEffects(notices.value))

function act(notice: Notice) {
  const { action } = notice
  if (!action) return
  if (action === 'retry') refetchAll()
  else if (action === 'checkPool') check()
  else router.push(target({ ...notice, action: action satisfies LinkAction }))
}
</script>

<template>
  <AppShell>
    <PageHead
      :dashboard="mode === 'ok'"
      :updated-at="updatedAt"
      :now="now.getTime()"
      :checking="checking"
      @check="check"
    />
    <StatusState
      v-if="mode === 'down'"
      :icon="ServerOff"
      :title="t('home.mode.down.title')"
      :text="t('home.mode.down.text')"
    >
      <UiButton variant="primary" @click="refetchAll">{{ t('home.action.retry') }}</UiButton>
    </StatusState>
    <StatusState v-else-if="mode === 'load'" :icon="LoaderCircle" :title="t('home.mode.load.title')">
      <UiSkeleton />
      <UiSkeleton />
    </StatusState>
    <StatusState
      v-else-if="mode === 'new'"
      :icon="Send"
      :title="t('home.mode.new.title')"
      :text="t('home.mode.new.text')"
    >
      <UiButton variant="primary" @click="router.push('/pool')">
        {{ t('home.action.openPool') }}
      </UiButton>
    </StatusState>
    <template v-else>
      <StatusHero :notice="notices[0]" @act="act" />
      <NoticeList v-if="notices.length > 1" :notices="notices.slice(1)" @act="act" />
      <MetricsRow :data="data" :slots="slots" />
      <div class="cols">
        <PoolCard :data="data" :slots="slots" />
        <TasksCard :data="data" :slots="slots" />
      </div>
      <div class="cols">
        <WrittenChart :points="data.history" :now="now.getTime()" :unknown="slots.chart?.value" />
        <BucketsCard :data="data" :slots="slots" />
      </div>
    </template>
    <UiToast
      v-if="toast"
      :key="toast.id"
      :tone="toast.tone"
      :message="toast.message"
      @close="closeToast"
    />
  </AppShell>
</template>

<style scoped>
.cols { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,360px),1fr));
  align-items:start; gap:var(--space-5); }
.cols > * { min-inline-size:0; }
</style>
