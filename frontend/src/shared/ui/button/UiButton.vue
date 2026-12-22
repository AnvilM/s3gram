<script setup lang="ts">
import { UiSpinner } from '@/shared/ui/spinner'

const {
  variant = 'secondary',
  size = 'md',
  type = 'button',
} = defineProps<{
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger'
  size?: 'sm' | 'md' | 'lg'
  type?: 'button' | 'submit'
  block?: boolean
  iconOnly?: boolean
  loading?: boolean
  /** Accessible name while the spinner replaces the label. */
  loadingLabel?: string
}>()
</script>

<template>
  <button
    :type="type"
    class="btn"
    :class="[
      `btn-${variant}`,
      { 'btn-sm': size === 'sm', 'btn-lg': size === 'lg', 'btn-block': block, 'btn-icon': iconOnly },
    ]"
    :aria-busy="loading || undefined"
    :aria-label="loading ? loadingLabel : undefined"
  >
    <UiSpinner v-if="loading" />
    <slot v-else />
  </button>
</template>
