<script setup lang="ts">
import { CircleAlert, CircleCheck } from '@/shared/icons'

const { tone } = defineProps<{ tone: 'error' | 'success' }>()
</script>

<template>
  <div class="banner" :class="`is-${tone}`" :role="tone === 'error' ? 'alert' : 'status'">
    <component :is="tone === 'error' ? CircleAlert : CircleCheck" class="icon" aria-hidden="true" />
    <span><slot /></span>
    <slot name="action" />
  </div>
</template>
