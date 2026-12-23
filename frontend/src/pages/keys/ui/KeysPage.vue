<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { KeyRound, RefreshCw, Search, ServerOff } from '@/shared/icons'
import { useDialogFlow } from '@/shared/lib/dialog-flow'
import { UiButton } from '@/shared/ui/button'
import { UiSkeleton } from '@/shared/ui/skeleton'
import { StatusState } from '@/shared/ui/status-state'
import { AppShell } from '@/widgets/app-shell'
import { useBucketsQuery } from '../api/queries'
import type { KeysDialog } from '../model/dialogs'
import { type BucketCatalog, draftOf, type KeyDraft } from '../model/draft'
import { filterKeys, type StatusFilter } from '../model/filter'
import { useKeyActions } from '../model/useKeyActions'
import { useKeysData } from '../model/useKeysData'
import CreateKeyDialog from './CreateKeyDialog.vue'
import DeleteKeyDialog from './DeleteKeyDialog.vue'
import KeyDialog from './KeyDialog.vue'
import KeyList from './KeyList.vue'
import KeysToolbar from './KeysToolbar.vue'
import KeyToast from './KeyToast.vue'
import SecretDialog from './SecretDialog.vue'

const { t } = useI18n()
const { keys, mode, showSkeleton, retry } = useKeysData()

const filter = ref<StatusFilter>('all')
const query = ref('')
const found = computed(() => filterKeys(keys.value ?? [], filter.value, query.value))

function reset() {
  filter.value = 'all'
  query.value = ''
}

const { dialog, open, close } = useDialogFlow<KeysDialog>()
const actions = useKeyActions({ open: openDialog, close: finish })
const { toast, closeToast, copied } = actions

function openDialog(next: KeysDialog) {
  closeToast()
  return open(next)
}

/** The draft of the open key: it outlives the dialogs of its flow and ignores polling. */
const draft = ref<KeyDraft>()

/** The key the open dialog is about. */
const selected = computed(() => {
  const current = dialog.value
  if (!current || !('id' in current)) return undefined
  return keys.value?.find((key) => key.access_key_id === current.id)
})

function openKey(id: string) {
  const key = keys.value?.find((item) => item.access_key_id === id)
  if (!key) return
  draft.value = draftOf(key)
  openDialog({ kind: 'key', id })
}

/** Ends the flow. */
function finish() {
  draft.value = undefined
  return close()
}

// The dialog of a key that is gone closes. A running write handles that itself.
watch([keys, () => actions.pending.value], () => {
  const current = dialog.value
  if (current && 'id' in current && !selected.value && !actions.pending.value) actions.dismiss()
})

const bucketsQuery = useBucketsQuery(
  () => dialog.value?.kind === 'create' || dialog.value?.kind === 'key',
)
const catalog = computed<BucketCatalog>(() => ({
  names: bucketsQuery.data.value,
  failed: !!bucketsQuery.error.value && !bucketsQuery.data.value,
  retry: () => bucketsQuery.refetch(),
}))
</script>

<template>
  <AppShell>
    <div class="page">
      <div>
        <h1 tabindex="-1">{{ t('keys.title') }}</h1>
        <p class="sub">{{ t('keys.sub') }}</p>
      </div>
      <StatusState
        v-if="mode === 'error'"
        :icon="ServerOff"
        :title="t('keys.error.title')"
        :text="t('keys.error.text')"
      >
        <UiButton @click="retry">
          <RefreshCw class="icon" aria-hidden="true" />
          {{ t('keys.error.retry') }}
        </UiButton>
      </StatusState>
      <div
        v-else-if="mode === 'load' && showSkeleton"
        class="loading"
        aria-busy="true"
        :aria-label="t('keys.loading')"
      >
        <UiSkeleton class="head" />
        <UiSkeleton class="tall" />
      </div>
      <StatusState
        v-else-if="mode === 'empty'"
        :icon="KeyRound"
        :title="t('keys.empty.title')"
        :text="t('keys.empty.text')"
      >
        <UiButton variant="primary" @click="openDialog({ kind: 'create' })">{{ t('keys.create') }}</UiButton>
      </StatusState>
      <template v-else-if="mode === 'data'">
        <KeysToolbar v-model:filter="filter" v-model:query="query" @create="openDialog({ kind: 'create' })" />
        <KeyList v-if="found.length" :keys="found" @open="openKey" />
        <StatusState
          v-else
          :icon="Search"
          :title="t('keys.noMatch.title')"
          :text="t('keys.noMatch.text')"
        >
          <UiButton @click="reset">{{ t('keys.noMatch.reset') }}</UiButton>
        </StatusState>
      </template>
    </div>
    <CreateKeyDialog
      v-if="dialog?.kind === 'create'"
      :actions="actions"
      :catalog="catalog"
      @close="finish"
    >
      <KeyToast :toast="toast" @close="closeToast" />
    </CreateKeyDialog>
    <SecretDialog
      v-else-if="dialog?.kind === 'secret'"
      :created="dialog.key"
      @copied="copied"
      @close="finish"
    >
      <KeyToast :toast="toast" @close="closeToast" />
    </SecretDialog>
    <KeyDialog
      v-else-if="dialog?.kind === 'key' && selected && draft"
      v-model:draft="draft"
      :access-key="selected"
      :actions="actions"
      :catalog="catalog"
      @copied="copied"
      @remove="openDialog({ kind: 'delete', id: selected.access_key_id })"
      @close="finish"
    >
      <KeyToast :toast="toast" @close="closeToast" />
    </KeyDialog>
    <DeleteKeyDialog
      v-else-if="dialog?.kind === 'delete' && selected"
      :name="selected.name"
      :busy="actions.pending.value === 'remove'"
      @cancel="openDialog({ kind: 'key', id: selected.access_key_id })"
      @confirm="actions.remove(selected.access_key_id)"
      @close="finish"
    >
      <KeyToast :toast="toast" @close="closeToast" />
    </DeleteKeyDialog>
    <KeyToast v-if="!dialog" :toast="toast" @close="closeToast" />
  </AppShell>
</template>

<style scoped>
.page { display:flex; flex-direction:column; gap:var(--space-6); inline-size:100%;
  max-inline-size:var(--w-content); margin-inline:auto; }
.sub { color:var(--text-secondary); max-inline-size:68ch; }
.loading { display:flex; flex-direction:column; gap:var(--space-6); }
.head { block-size:3.25rem; }
.tall { block-size:24rem; }
</style>
