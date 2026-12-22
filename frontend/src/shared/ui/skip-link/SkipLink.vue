<script setup lang="ts">
defineProps<{ href: string }>()
</script>

<template>
  <a class="btn btn-secondary skip" :href="href"><slot /></a>
</template>
