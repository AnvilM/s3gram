<script setup lang="ts">
import { ref, useTemplateRef } from 'vue'
import { Eye, EyeOff } from '@/shared/icons'
import { UiButton } from '@/shared/ui/button'
import { TextField } from '@/shared/ui/text-field'

defineProps<{
  label: string
  showLabel: string
  hideLabel: string
  hint?: string
  error?: string
}>()
const value = defineModel<string>({ required: true })

const visible = ref(false)
const field = useTemplateRef('field')
defineExpose({ focus: () => field.value?.focus() })
</script>

<template>
  <TextField
    ref="field"
    v-model="value"
    :type="visible ? 'text' : 'password'"
    :label="label"
    :hint="hint"
    :error="error"
  >
    <template #action>
      <UiButton
        variant="ghost"
        icon-only
        :aria-label="visible ? hideLabel : showLabel"
        @click="visible = !visible"
      >
        <component :is="visible ? EyeOff : Eye" class="icon icon-md" aria-hidden="true" />
      </UiButton>
    </template>
  </TextField>
</template>
