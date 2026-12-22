<script setup lang="ts">
const { as = 'div' } = defineProps<{ as?: 'div' | 'form' | 'section' }>()
</script>

<template>
  <component :is="as" class="card">
    <slot />
  </component>
</template>
