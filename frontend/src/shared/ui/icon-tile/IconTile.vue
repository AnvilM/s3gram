<script setup lang="ts">
const { size = 'md', hue } = defineProps<{ size?: 'md' | 'lg'; hue?: 'violet' | 'teal' | 'pink' }>()
</script>

<template>
  <span class="tile" :class="[{ 'tile-lg': size === 'lg' }, hue && `hue-${hue}`]" aria-hidden="true">
    <slot />
  </span>
</template>

<style scoped>
.tile { display:inline-grid; place-items:center; flex:none;
  inline-size:var(--control-sm); block-size:var(--control-sm); border-radius:var(--radius-md);
  background:var(--bg-subtle); color:var(--text-primary); }
.tile-lg { inline-size:4rem; block-size:4rem; border-radius:var(--radius-lg); }
.hue-violet { background:var(--violet-bg); color:var(--violet-fg); }
.hue-pink { background:var(--pink-bg); color:var(--pink-fg); }
.hue-teal { background:var(--teal-bg); color:var(--teal-fg); }
</style>
