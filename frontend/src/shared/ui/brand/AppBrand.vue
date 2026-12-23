<script setup lang="ts">
import { IconTile } from '@/shared/ui/icon-tile'
import AppLogo from './AppLogo.vue'
</script>

<template>
  <div class="brand">
    <IconTile><AppLogo class="icon icon-md" /></IconTile>
    S3Gram
  </div>
</template>

<style scoped>
.brand { display:flex; align-items:center; gap:var(--space-3); font-size:var(--text-h3); font-weight:600; }
</style>
