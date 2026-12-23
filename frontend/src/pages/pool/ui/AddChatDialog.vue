<script setup lang="ts">
import { computed, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { UiSegmented } from '@/shared/ui/segmented'
import { TextField } from '@/shared/ui/text-field'
import { useChatForm } from '../model/useChatForm'
import type { PoolActions } from '../model/usePoolActions'
import FormDialog from './FormDialog.vue'

const props = defineProps<{ actions: PoolActions }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()

const idInput = useTemplateRef('idInput')
const labelInput = useTemplateRef('labelInput')
const { type, id, label, submit, busy, problem } = useChatForm(props.actions, (name) =>
  (name === 'label' ? labelInput : idInput).value?.focus(),
)
const { value: idValue, error: idError } = id
const { value: labelValue, error: labelError } = label

const types = computed(() => [
  { value: 'inbox' as const, label: t('pool.form.inbox') },
  { value: 'storage' as const, label: t('pool.form.storage') },
])
</script>

<template>
  <FormDialog
    :title="t('pool.addChat')"
    :submit-label="t('pool.addChat')"
    :busy="busy"
    :problem="problem"
    @close="emit('close')"
    @submit="submit"
  >
    <div class="type">
      <p class="t-label">{{ t('pool.form.chatType') }}</p>
      <UiSegmented v-model="type" :options="types" :label="t('pool.form.chatType')" />
      <p class="t-meta">{{ t('pool.form.chatTypeHint') }}</p>
    </div>
    <TextField
      ref="idInput"
      v-model="idValue"
      :label="t('pool.form.chatId')"
      :hint="t('pool.form.chatIdHint')"
      :error="idError && t(`pool.form.${idError}`)"
      autocomplete="off"
      spellcheck="false"
      @blur="id.check()"
    />
    <TextField
      ref="labelInput"
      v-model="labelValue"
      :label="t('pool.form.label')"
      :hint="t('pool.form.labelOptional')"
      :error="labelError && t(`pool.form.${labelError}`)"
      autocomplete="off"
      @blur="label.check()"
    />
    <div class="panel">
      <p class="t-label">{{ t('pool.form.beforeTitle') }}</p>
      <p>{{ t('pool.form.beforeText') }}</p>
    </div>
    <template #toast><slot /></template>
  </FormDialog>
</template>

<style scoped>
.type { display:flex; flex-direction:column; gap:var(--space-2); }
.panel { padding:var(--space-4); background:var(--bg-subtle); border-radius:var(--radius-lg); }
</style>
