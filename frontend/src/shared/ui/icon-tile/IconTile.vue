<script setup lang="ts">
const { size = 'md' } = defineProps<{ size?: 'md' | 'lg' }>()
</script>

<template>
  <span class="tile" :class="{ 'tile-lg': size === 'lg' }" aria-hidden="true">
    <slot />
  </span>
</template>

<style scoped>
.tile { display:inline-grid; place-items:center; flex:none;
  inline-size:var(--control-sm); block-size:var(--control-sm); border-radius:var(--radius-md);
  background:var(--bg-subtle); color:var(--text-primary); }
.tile-lg { inline-size:4rem; block-size:4rem; border-radius:var(--radius-lg); }
</style>
