<script setup lang="ts">
import { UiButton } from '@/shared/ui/button'

defineProps<{ href: string }>()
</script>

<template>
  <UiButton class="skip" :href="href"><slot /></UiButton>
</template>

<style scoped>
.skip { position:absolute; inset-inline-start:var(--space-4); inset-block-start:var(--space-4);
  z-index:var(--z-header); transform:translateY(-200%); }
.skip:focus-visible { transform:none; }
</style>
