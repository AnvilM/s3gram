<script setup lang="ts">
import { CircleAlert } from '@/shared/icons'

defineProps<{ error?: string; hint?: string }>()
</script>

<template>
  <p class="field-msg" :class="{ 'is-error': error }" aria-live="polite">
    <CircleAlert v-if="error" class="icon" aria-hidden="true" />
    <span>{{ error || hint }}</span>
  </p>
</template>
