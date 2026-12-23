<script setup lang="ts">
import { computed, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { UiButton } from '@/shared/ui/button'
import { DialogActions, UiDialog } from '@/shared/ui/dialog'
import { FieldMessage, TextField } from '@/shared/ui/text-field'
import { type BucketCatalog, emptyDraft } from '../model/draft'
import type { KeyActions } from '../model/useKeyActions'
import { useKeyForm } from '../model/useKeyForm'
import ScopeFields from './ScopeFields.vue'

const props = defineProps<{ actions: KeyActions; catalog: BucketCatalog }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()

const draft = ref(emptyDraft())
const busy = computed(() => props.actions.pending.value === 'create')

const nameInput = useTemplateRef('nameInput')
const scopeFields = useTemplateRef('scopeFields')
const { nameError, scopeError, failed, checkName, submit } = useKeyForm(draft, (field) =>
  (field === 'name' ? nameInput : scopeFields).value?.focus(),
)
</script>

<template>
  <UiDialog
    :open="true"
    :title="t('keys.createDialog.title')"
    :close-label="t('keys.dialog.close')"
    :busy="busy"
    @update:open="(open) => !open && emit('close')"
  >
    <form class="form" novalidate @submit.prevent="submit(() => actions.create(draft))">
      <TextField
        ref="nameInput"
        v-model="draft.name"
        :label="t('keys.form.name')"
        :hint="t('keys.form.nameHint')"
        :error="nameError && t(`keys.form.${nameError}`)"
        autocomplete="off"
        autofocus
        @blur="checkName()"
      />
      <ScopeFields
        ref="scopeFields"
        v-model:mode="draft.mode"
        v-model:scope="draft.scope"
        v-model:buckets="draft.buckets"
        :catalog="catalog"
        :error="scopeError"
      />
      <FieldMessage v-if="failed" role="alert" :error="t('keys.form.createFailed')" />
      <DialogActions>
        <UiButton variant="ghost" @click="!busy && emit('close')">{{ t('keys.dialog.cancel') }}</UiButton>
        <UiButton type="submit" variant="primary" :loading="busy" :loading-label="t('keys.create')">
          {{ t('keys.create') }}
        </UiButton>
      </DialogActions>
    </form>
    <slot />
  </UiDialog>
</template>

<style scoped>
.form { display:flex; flex-direction:column; gap:var(--space-5); }
</style>
