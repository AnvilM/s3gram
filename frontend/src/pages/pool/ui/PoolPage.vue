<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { botName, chatName } from '@/entities/pool'
import { Plus, RefreshCw, Send, ServerOff } from '@/shared/icons'
import { UiButton } from '@/shared/ui/button'
import { UiSegmented } from '@/shared/ui/segmented'
import { UiSkeleton } from '@/shared/ui/skeleton'
import { StatusState } from '@/shared/ui/status-state'
import { AppShell } from '@/widgets/app-shell'
import { type BannerAction, buildBanner } from '../model/banner'
import { dialogOfHash, SECTIONS, useHashSection } from '../model/hash'
import { inScheme } from '../model/scheme'
import { usePoolActions } from '../model/usePoolActions'
import { usePoolData } from '../model/usePoolData'
import { type PoolDialog, type Target, usePoolDialogs } from '../model/usePoolDialogs'
import AddBotDialog from './AddBotDialog.vue'
import AddChatDialog from './AddChatDialog.vue'
import BotsSection from './BotsSection.vue'
import ChatsSection from './ChatsSection.vue'
import DeleteDialog from './DeleteDialog.vue'
import DeletesSection from './DeletesSection.vue'
import EntityDialog from './EntityDialog.vue'
import LoadSection from './LoadSection.vue'
import PoolBanner from './PoolBanner.vue'
import PoolToast from './PoolToast.vue'
import RenameDialog from './RenameDialog.vue'
import TasksDialog from './TasksDialog.vue'
import TokenDialog from './TokenDialog.vue'

const { t } = useI18n()
const route = useRoute()
const section = useHashSection()
const { dialog, open, close } = usePoolDialogs()
const { mode, data, showSkeleton, retry, queries } = usePoolData(
  section,
  () => dialog.value?.kind === 'entity',
)
const actions = usePoolActions(close)
const { pending, toast, closeToast } = actions

const banner = computed(() => data.value && buildBanner(data.value))
const tabs = computed(() => SECTIONS.map((value) => ({ value, label: t(`pool.tabs.${value}`) })))
const addLabel = computed(() => {
  if (section.value === 'bots') return t('pool.addBot')
  return section.value === 'chats' ? t('pool.addChat') : ''
})

function openDialog(next: PoolDialog, options?: { fromLink: boolean }) {
  closeToast()
  open(next, options)
}

const openEntity = (target: Target, id: number) => openDialog({ kind: 'entity', target, id })

/** The entity the open dialog is about. */
const subject = computed(() => {
  const current = dialog.value
  if (!data.value || !current || !('id' in current)) return undefined
  const { target, id } = current
  const bot = target === 'bot' ? data.value.bots.find((item) => item.id === id) : undefined
  const chat = target === 'chat' ? data.value.chats.find((item) => item.id === id) : undefined
  const entity = bot ?? chat
  if (!entity) return undefined
  const { placement } = data.value
  return {
    target,
    id,
    label: entity.label,
    name: target === 'bot' ? botName(bot, id) : chatName(chat, id),
    used: !!placement && inScheme(placement, target, id),
  }
})

function act({ kind, target, id }: BannerAction) {
  if (kind === 'open') openEntity(target, id)
  else if (kind === 'check') actions.check(target, id, 'banner')
  else openDialog({ kind: 'token', target, id })
}

function add() {
  openDialog({ kind: section.value === 'chats' ? 'addChat' : 'addBot' })
}

// A link to a dialog is applied once the pool is read, then gives way to the hash of its section.
watch(
  [() => route.hash, mode],
  ([hash]) => {
    const link = dialogOfHash(hash)
    if (!link || (mode.value !== 'data' && mode.value !== 'empty')) return
    section.value = link.section
    const next = link.dialog
    if ('id' in next) {
      const items = next.target === 'bot' ? data.value?.bots : data.value?.chats
      if (!items?.some((item) => item.id === next.id)) return
    } else if (!data.value) return
    openDialog(next, { fromLink: true })
  },
  { immediate: true },
)

// Dialogs do not outlive the data they act on.
watch(mode, (value) => {
  if (value === 'data') return
  closeToast()
  if (!(value === 'empty' && dialog.value?.kind === 'addBot')) close()
})
// The dialog of an entity that is gone closes.
watch(data, (value) => {
  if (value && dialog.value && 'id' in dialog.value && !subject.value) close()
})
</script>

<template>
  <AppShell>
    <div>
      <h1 tabindex="-1">{{ t('pool.title') }}</h1>
      <p class="sub">{{ t('pool.sub') }}</p>
    </div>
    <StatusState
      v-if="mode === 'error'"
      :icon="ServerOff"
      :title="t('pool.error.title')"
      :text="t('pool.error.text')"
    >
      <UiButton @click="retry">
        <RefreshCw class="icon" aria-hidden="true" />
        {{ t('pool.error.retry') }}
      </UiButton>
    </StatusState>
    <div
      v-else-if="mode === 'load' && showSkeleton"
      class="loading"
      aria-busy="true"
      :aria-label="t('pool.loading')"
    >
      <UiSkeleton />
      <UiSkeleton class="tall" />
    </div>
    <StatusState
      v-else-if="mode === 'empty'"
      :icon="Send"
      :title="t('pool.empty.title')"
      :text="t('pool.empty.text')"
    >
      <UiButton variant="primary" @click="openDialog({ kind: 'addBot' })">
        {{ t('pool.addBot') }}
      </UiButton>
    </StatusState>
    <template v-else-if="data">
      <PoolBanner
        v-if="banner"
        :banner="banner"
        :checking="pending.has('banner')"
        @act="act"
      />
      <div class="bar">
        <UiSegmented v-model="section" class="tabs" :options="tabs" :label="t('pool.tabs.label')" />
        <UiButton v-if="addLabel" class="add" variant="primary" :aria-label="addLabel" :title="addLabel" @click="add">
          <Plus class="icon" aria-hidden="true" />
          <span class="add-text">{{ addLabel }}</span>
        </UiButton>
      </div>
      <BotsSection
        v-if="section === 'bots'"
        :data="data"
        @open="(id) => openEntity('bot', id)"
      />
      <ChatsSection
        v-else-if="section === 'chats'"
        :data="data"
        @open="(id) => openEntity('chat', id)"
      />
      <DeletesSection
        v-else-if="section === 'deletes'"
        :counts="queries.deleteCounts"
        :errors="queries.deleteErrors"
        :queue="queries.deleteQueue"
        @show="(state) => openDialog({ kind: 'tasks', state })"
      />
      <LoadSection
        v-else
        :data="data"
        :pair-limits="queries.pairLimits"
        :bot-limits="queries.botLimits"
        :cache="queries.cache"
      />
    </template>
    <EntityDialog
      v-if="data && dialog?.kind === 'entity'"
      :key="`${dialog.target}:${dialog.id}`"
      :data="data"
      :target="dialog.target"
      :id="dialog.id"
      :placement="queries.placement"
      :warnings="queries.warnings"
      :pair-limits="queries.pairLimits"
      :checking="pending.has('check')"
      @close="close"
      @check="actions.check(dialog.target, dialog.id, 'check')"
      @rename="openDialog({ kind: 'rename', target: dialog.target, id: dialog.id })"
      @remove="openDialog({ kind: 'delete', target: dialog.target, id: dialog.id })"
      @token="openDialog({ kind: 'token', target: dialog.target, id: dialog.id })"
    >
      <PoolToast :toast="toast" @close="closeToast" />
    </EntityDialog>
    <RenameDialog
      v-else-if="subject && dialog?.kind === 'rename'"
      :target="subject.target"
      :id="subject.id"
      :initial="subject.label"
      :actions="actions"
      @close="close"
    >
      <PoolToast :toast="toast" @close="closeToast" />
    </RenameDialog>
    <DeleteDialog
      v-else-if="subject && dialog?.kind === 'delete'"
      :target="subject.target"
      :name="subject.name"
      :used="subject.used"
      :busy="pending.has('delete')"
      @close="close"
      @confirm="actions.remove(subject.target, subject.id)"
    >
      <PoolToast :toast="toast" @close="closeToast" />
    </DeleteDialog>
    <TokenDialog
      v-else-if="subject && dialog?.kind === 'token'"
      :id="subject.id"
      :actions="actions"
      @close="close"
    >
      <PoolToast :toast="toast" @close="closeToast" />
    </TokenDialog>
    <TasksDialog
      v-if="data && dialog?.kind === 'tasks'"
      :key="dialog.state"
      :data="data"
      :state="dialog.state"
      @close="close"
    />
    <AddBotDialog v-if="dialog?.kind === 'addBot'" :actions="actions" @close="close">
      <PoolToast :toast="toast" @close="closeToast" />
    </AddBotDialog>
    <AddChatDialog v-else-if="dialog?.kind === 'addChat'" :actions="actions" @close="close">
      <PoolToast :toast="toast" @close="closeToast" />
    </AddChatDialog>
    <PoolToast v-if="!dialog" :toast="toast" @close="closeToast" />
  </AppShell>
</template>

<style scoped>
.sub { color:var(--text-secondary); max-inline-size:68ch; }
.loading { display:flex; flex-direction:column; gap:var(--space-5); }
.tall { block-size:18rem; }
.bar { display:flex; align-items:center; justify-content:space-between; gap:var(--space-2); }
.bar .add { flex:none; margin-inline-start:auto; }
@media (max-width:639px) {
  .bar .add { inline-size:var(--control-sm); min-block-size:var(--control-sm); padding:0; }
  .add-text { display:none; }
}
@media (max-width:439px) { .tabs { flex:1; } }
</style>
