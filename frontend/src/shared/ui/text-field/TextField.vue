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
    <label :for="id">{{ label }}</label>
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
