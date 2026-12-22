<script setup lang="ts">
import { useMutation, useQueryClient } from '@tanstack/vue-query'
import { X } from '@lucide/vue'
import { reactive, ref, useTemplateRef } from 'vue'
import { api, errorText } from '@/shared/api/client'

const props = defineProps<{ kind: 'bots' | 'chats' }>()
const dialog = useTemplateRef<HTMLDialogElement>('dialog')
const form = reactive({ token: '', id: '', label: '', type: 'inbox' })
const invalid = ref(false)
const client = useQueryClient()
const save = useMutation({
  mutationFn: () => api(`/pool/${props.kind}`, {
    method: 'POST',
    body: props.kind === 'bots'
      ? { token: form.token.trim(), label: form.label }
      : { id: Number(form.id), type: form.type, label: form.label },
  }),
  onSuccess: async () => {
    await client.invalidateQueries({ queryKey: ['pool'] })
    dialog.value?.close()
  },
})
function open() {
  Object.assign(form, { token: '', id: '', label: '' })
  invalid.value = false
  save.reset()
  dialog.value?.showModal()
}
function submit() {
  invalid.value = props.kind === 'bots' ? !form.token.trim() : !/^-?\d+$/.test(form.id.trim())
  if (invalid.value) dialog.value?.querySelector('input')?.focus()
  else if (!save.isPending.value) save.mutate()
}
defineExpose({ open })
</script>
<template>
  <dialog ref="dialog" class="dialog" :aria-labelledby="`${kind}-title`">
    <form class="stack" novalidate @submit.prevent="submit">
      <div class="actions" style="justify-content: space-between">
        <h2 :id="`${kind}-title`" class="t-h3">{{ $t(`add.${kind}`) }}</h2>
        <button type="button" class="btn btn-icon btn-ghost" :aria-label="$t('close')" @click="dialog?.close()"><X class="icon-md" /></button>
      </div>
      <div class="field">
        <label :for="`${kind}-key`">{{ kind === 'bots' ? $t('botToken') : $t('chatId') }}</label>
        <input v-if="kind === 'bots'" :id="`${kind}-key`" v-model="form.token" class="input" type="password" autocomplete="off" :aria-invalid="invalid">
        <input v-else :id="`${kind}-key`" v-model="form.id" class="input" autocomplete="off" :aria-invalid="invalid">
        <p v-if="invalid" class="field-msg is-error" role="alert">{{ kind === 'bots' ? $t('enterToken') : $t('enterChatId') }}</p>
      </div>
      <fieldset v-if="kind === 'chats'" class="segmented" :aria-label="$t('chatType')">
        <label v-for="type in ['inbox', 'storage']" :key="type">
          <input v-model="form.type" type="radio" :value="type"><span>{{ $t(`type.${type}`) }}</span>
        </label>
      </fieldset>
      <div class="field">
        <label :for="`${kind}-label`">{{ $t('label') }}</label>
        <input :id="`${kind}-label`" v-model="form.label" class="input">
      </div>
      <p v-if="save.error.value" class="field-msg is-error" role="alert">{{ errorText(save.error.value) ?? $t('saveError') }}</p>
      <button type="submit" class="btn btn-primary btn-block" :aria-busy="save.isPending.value">
        <span v-if="save.isPending.value" class="spinner" />{{ $t(`add.${kind}`) }}
      </button>
    </form>
  </dialog>
</template>
