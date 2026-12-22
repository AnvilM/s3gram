<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import type { Placement } from '@/entities/placement'
import { RefreshCw, Send, ServerOff } from '@/shared/icons'
import { UiButton } from '@/shared/ui/button'
import { UiSkeleton } from '@/shared/ui/skeleton'
import { StatusState } from '@/shared/ui/status-state'
import { UiToast } from '@/shared/ui/toast'
import { AppShell } from '@/widgets/app-shell'
import { candidates, members, unassigned } from '../model/memberView'
import { withMembers, withoutMember } from '../model/placement'
import type { Role } from '../model/roles'
import { type Route, routeStatus } from '../model/routeStatus'
import { usePlacementData } from '../model/usePlacementData'
import { useSavePlacement } from '../model/useSavePlacement'
import AddDialog from './AddDialog.vue'
import RouteSection from './RouteSection.vue'
import UnassignedCard from './UnassignedCard.vue'

const { t } = useI18n()
const router = useRouter()
const { mode, data, showSkeleton, retry, markUnread } = usePlacementData()

const ROUTES: [Route, Role, Role][] = [
  ['upload', 'uploadBot', 'inboxChat'],
  ['copy', 'copyBot', 'storageChat'],
]

const view = computed(() => {
  const value = data.value
  if (!value) return undefined
  const node = (role: Role) => ({ role, rows: members(role, value) })
  return {
    routes: ROUTES.map(([route, bot, chat]) => ({
      route,
      status: routeStatus(route, value),
      nodes: [node(bot), node(chat)] as [ReturnType<typeof node>, ReturnType<typeof node>],
    })),
    unassigned: unassigned(value),
  }
})

interface Toast {
  /** Distinct for every toast, so that each one gets its own lifetime. */
  id: number
  tone: 'success' | 'error'
  message: string
  /** The placement that "Undo" saves. */
  previous?: Placement
}

const toast = shallowRef<Toast>()
let lastId = 0

function show(tone: Toast['tone'], message: string, previous?: Placement) {
  toast.value = { id: ++lastId, tone, message, previous }
}

function closeToast() {
  toast.value = undefined
}

/** The role for which the dialog is open. */
const adding = shallowRef<Role | null>(null)
const addable = computed(() =>
  adding.value && data.value ? candidates(adding.value, data.value) : [],
)

function closeAll() {
  adding.value = null
  closeToast()
}

// The dialog and the toast do not outlive the data they act on.
watch(mode, (value) => {
  if (value !== 'data') closeAll()
})

const { save, pendingKey } = useSavePlacement({
  markUnread,
  onUnread: closeAll,
  onFail: (key) => show('error', t(`settings.toast.${key}`)),
})

function remove(role: Role, id: number) {
  const previous = data.value!.placement
  save({ next: withoutMember(previous, role, id), pressed: `remove:${role}:${id}` }, () =>
    show('success', t('settings.toast.removed'), previous),
  )
}

function undo() {
  const previous = toast.value?.previous
  if (previous) save({ next: previous, pressed: 'undo' }, closeToast)
}

function openDialog(role: Role) {
  closeToast()
  adding.value = role
}

function add(ids: number[]) {
  const next = withMembers(data.value!.placement, adding.value!, ids)
  save({ next, pressed: 'add' }, closeAll)
}
</script>

<template>
  <AppShell>
    <div>
      <h1 tabindex="-1">{{ t('settings.title') }}</h1>
      <p class="sub">{{ t('settings.sub') }}</p>
    </div>
    <StatusState
      v-if="mode === 'error'"
      :icon="ServerOff"
      :title="t('settings.error.title')"
      :text="t('settings.error.text')"
    >
      <UiButton @click="retry">
        <RefreshCw class="icon" aria-hidden="true" />
        {{ t('settings.error.retry') }}
      </UiButton>
    </StatusState>
    <div
      v-else-if="mode === 'load' && showSkeleton"
      class="loading"
      aria-busy="true"
      :aria-label="t('settings.loading')"
    >
      <UiSkeleton />
      <UiSkeleton class="tall" />
    </div>
    <StatusState
      v-else-if="mode === 'empty'"
      :icon="Send"
      :title="t('settings.empty.title')"
      :text="t('settings.empty.text')"
    >
      <UiButton variant="primary" @click="router.push('/pool')">{{ t('settings.empty.action') }}</UiButton>
    </StatusState>
    <div v-else-if="view" class="flow">
      <RouteSection
        v-for="section in view.routes"
        :key="section.route"
        v-bind="section"
        :pending-key="pendingKey"
        @remove="remove"
        @add="openDialog"
      />
      <UnassignedCard v-if="view.unassigned.length" :rows="view.unassigned" />
    </div>
    <AddDialog
      v-if="view"
      :role="adding"
      :candidates="addable"
      :pending-key="pendingKey"
      @close="adding = null"
      @submit="add"
    >
      <UiToast
        v-if="toast && adding"
        :key="toast.id"
        :tone="toast.tone"
        :message="toast.message"
        :action-label="toast.previous && t('settings.toast.undo')"
        :action-loading="pendingKey === 'undo'"
        @action="undo"
        @close="closeToast"
      />
    </AddDialog>
    <UiToast
      v-if="toast && !adding"
      :key="toast.id"
      :tone="toast.tone"
      :message="toast.message"
      :action-label="toast.previous && t('settings.toast.undo')"
      :action-loading="pendingKey === 'undo'"
      @action="undo"
      @close="closeToast"
    />
  </AppShell>
</template>

<style scoped>
.sub { color:var(--text-secondary); max-inline-size:68ch; }
.loading { display:flex; flex-direction:column; gap:var(--space-5); }
.tall { block-size:18rem; }
.flow { display:flex; flex-direction:column; gap:var(--space-7); }
</style>
