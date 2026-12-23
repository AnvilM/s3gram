<script setup lang="ts">
const { value, max, label, limit } = defineProps<{
  value: number
  max: number
  label: string
  /** `max` is a limit: reaching it colors the meter as a warning. */
  limit?: boolean
}>()
</script>

<template>
  <progress
    class="meter"
    :class="{ 'is-full': limit && value >= max }"
    :value="value"
    :max="Math.max(max, 1)"
    :aria-label="label"
  />
</template>

<style scoped>
.meter { display:block; appearance:none; inline-size:100%; block-size:6px; overflow:hidden; border:0;
  border-radius:var(--radius-full); background:var(--bg-subtle); }
.meter::-webkit-progress-bar { background:var(--bg-subtle); }
.meter::-webkit-progress-value { background:var(--text-secondary); }
.meter::-moz-progress-bar { background:var(--text-secondary); }
.meter.is-full::-webkit-progress-value { background:var(--warning-fg); }
.meter.is-full::-moz-progress-bar { background:var(--warning-fg); }
</style>
