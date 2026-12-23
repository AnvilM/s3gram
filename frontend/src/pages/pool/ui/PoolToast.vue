<script setup lang="ts">
import { UiToast } from '@/shared/ui/toast'
import type { Toast } from '../model/usePoolActions'

// Rendered inside the open dialog, if there is one: a modal dialog covers the rest of the page.
defineProps<{ toast: Toast | undefined }>()
defineEmits<{ close: [] }>()
</script>

<template>
  <UiToast
    v-if="toast"
    :key="toast.id"
    :tone="toast.tone"
    :message="toast.message"
    @close="$emit('close')"
  />
</template>
