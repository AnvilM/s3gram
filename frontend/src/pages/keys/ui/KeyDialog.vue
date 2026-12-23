<script setup lang="ts">
import { computed, nextTick, useId, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AccessKey } from '@/entities/access-key'
import { date } from '@/shared/lib/format'
import { UiBadge } from '@/shared/ui/badge'
import { UiButton } from '@/shared/ui/button'
import { UiSwitch } from '@/shared/ui/choice'
import { UiCopyField } from '@/shared/ui/copy-field'
import { UiDialog } from '@/shared/ui/dialog'
import { UiDisclosure } from '@/shared/ui/disclosure'
import { FieldMessage, TextField } from '@/shared/ui/text-field'
import type { BucketCatalog, KeyDraft } from '../model/draft'
import type { KeyActions } from '../model/useKeyActions'
import { useKeyForm } from '../model/useKeyForm'
import ScopeFields from './ScopeFields.vue'

const props = defineProps<{ accessKey: AccessKey; actions: KeyActions; catalog: BucketCatalog }>()
const draft = defineModel<KeyDraft>('draft', { required: true })
const emit = defineEmits<{ close: []; remove: []; copied: [ok: boolean] }>()
const { t } = useI18n()

const formId = useId()
const busy = computed(() => !!props.actions.pending.value)
const saving = computed(() => props.actions.pending.value === 'save')

const nameInput = useTemplateRef('nameInput')
const scopeFields = useTemplateRef('scopeFields')
const { nameError, scopeError, failed, checkName, submit } = useKeyForm(draft, (field) =>
  (field === 'name' ? nameInput : scopeFields).value?.focus(),
)

// The message stands at the end of the scrolled body.
const failure = useTemplateRef('failure')
watch(failed, async (value) => {
  if (!value) return
  await nextTick()
  failure.value?.scrollIntoView({ block: 'nearest' })
})
</script>

<template>
  <UiDialog
    :open="true"
    tall
    :title="accessKey.name"
    :close-label="t('keys.dialog.close')"
    :busy="busy"
    @update:open="(open) => !open && emit('close')"
  >
    <form
      :id="formId"
      class="form"
      novalidate
      @submit.prevent="submit(() => actions.save(accessKey, draft))"
    >
      <div v-if="accessKey.status === 'disabled'">
        <UiBadge>{{ t('keys.disabled') }}</UiBadge>
      </div>
      <UiCopyField
        :caption="t('keys.card.id')"
        :value="accessKey.access_key_id"
        @copied="(ok) => emit('copied', ok)"
      />
      <UiSwitch
        :checked="accessKey.status === 'active'"
        :busy="actions.pending.value === 'toggle'"
        @change="(checked) => actions.toggle(accessKey.access_key_id, checked)"
      >
        {{ t('keys.card.enabled') }}
      </UiSwitch>
      <TextField
        ref="nameInput"
        v-model="draft.name"
        :label="t('keys.form.name')"
        :error="nameError && t(`keys.form.${nameError}`)"
        autocomplete="off"
        @blur="checkName()"
      />
      <ScopeFields
        ref="scopeFields"
        v-model:mode="draft.mode"
        v-model:scope="draft.scope"
        v-model:buckets="draft.buckets"
        :catalog="catalog"
        :stored="accessKey.buckets"
        :error="scopeError"
      />
      <UiDisclosure :title="t('keys.card.technical')">
        <p class="t-meta">
          {{
            t('keys.card.dates', {
              created: date(accessKey.created_at),
              updated: date(accessKey.updated_at),
            })
          }}
        </p>
      </UiDisclosure>
      <div v-if="failed" ref="failure">
        <FieldMessage role="alert" :error="t('keys.form.saveFailed')" />
      </div>
    </form>
    <slot />

    <template #actions>
      <UiButton class="action danger" variant="ghost" @click="!busy && emit('remove')">
        {{ t('keys.card.delete') }}
      </UiButton>
      <UiButton class="action" variant="ghost" @click="!busy && emit('close')">
        {{ t('keys.dialog.cancel') }}
      </UiButton>
      <UiButton
        class="action"
        type="submit"
        variant="primary"
        :form="formId"
        :loading="saving"
        :loading-label="t('keys.card.save')"
      >
        {{ t('keys.card.save') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.action { min-inline-size:0; }
.form { display:flex; flex-direction:column; gap:var(--space-5); overflow-wrap:anywhere; }
.btn.danger { margin-inline-end:auto; color:var(--error-fg); }
@media (max-width:639px) {
  .btn.action { padding-inline:var(--space-2); font-size:var(--text-meta); }
}
</style>
