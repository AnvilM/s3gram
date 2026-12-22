<script setup lang="ts">
const { as = 'div' } = defineProps<{ as?: 'div' | 'form' | 'section' }>()
</script>

<template>
  <component :is="as" class="card">
    <slot />
  </component>
</template>

<style scoped>
.card { padding:var(--space-5); background:var(--bg-surface);
  border:1px solid var(--border-subtle); border-radius:var(--radius-xl); }
@media (min-width:640px) { .card { padding:var(--space-6); } }
</style>
