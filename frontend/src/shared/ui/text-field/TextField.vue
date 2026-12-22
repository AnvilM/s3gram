<script setup lang="ts">
import { useId, useTemplateRef } from 'vue'
import FieldMessage from './FieldMessage.vue'

// Attributes (autocomplete, placeholder, readonly, events) go to the input.
defineOptions({ inheritAttrs: false })

const { type = 'text' } = defineProps<{
  label: string
  type?: 'text' | 'password'
  hint?: string
  error?: string
}>()
const value = defineModel<string>({ required: true })

const id = useId()
const input = useTemplateRef('input')
defineExpose({ focus: () => input.value?.focus() })
</script>

<template>
  <div class="field">
    <!-- Without .prevent, pressing the label blurs the input until the button is released. -->
    <label :for="id" @mousedown.prevent>{{ label }}</label>
    <div class="input-wrap" :class="{ 'has-action': $slots.action }">
      <input
        :id="id"
        ref="input"
        v-model="value"
        v-bind="$attrs"
        class="input"
        :type="type"
        :aria-invalid="error ? true : undefined"
        :aria-describedby="`${id}-msg`"
      />
      <div v-if="$slots.action" class="input-action">
        <slot name="action" />
      </div>
    </div>
    <FieldMessage :id="`${id}-msg`" :error="error" :hint="hint" />
  </div>
</template>

<style scoped>
.field { display:flex; flex-direction:column; gap:var(--space-2); }
.field label { align-self:flex-start; font-size:var(--text-label); font-weight:500; }
.input { inline-size:100%; min-block-size:var(--control-md); padding:var(--space-3) var(--space-4);
  background:var(--bg-surface); border:1px solid var(--border-control); border-radius:var(--radius-md);
  font-size:var(--text-body); box-shadow:0 0 0 0 transparent;
  transition:border-color var(--dur-focus) ease-out,box-shadow var(--dur-focus) ease-out; }
.input::placeholder { color:var(--text-tertiary); }
.input:focus,.input:focus-visible { outline:2px solid transparent; outline-offset:0;
  border-color:var(--accent); box-shadow:0 0 0 1px var(--accent); }
.input[aria-invalid="true"] { border:1px solid var(--error-fg); box-shadow:0 0 0 1px var(--error-fg); }
.input[aria-invalid="true"]:focus { border-color:var(--error-fg); box-shadow:0 0 0 2px var(--error-fg); }
.input-wrap { position:relative; display:flex; }
.input-wrap.has-action .input { padding-inline-end:var(--space-8); }
.input-action { position:absolute; inset-inline-end:0; inset-block:0; display:flex; align-items:center; }
.input-action :deep(.btn:focus-visible) { outline-offset:-6px; }
</style>
