<script setup lang="ts">
import { useId } from 'vue'
import { Search } from '@/shared/icons'

defineProps<{ label: string; placeholder: string }>()
const value = defineModel<string>({ required: true })

const id = useId()
</script>

<template>
  <div class="search">
    <label class="hidden-label" :for="id">{{ label }}</label>
    <Search class="icon" aria-hidden="true" />
    <input :id="id" v-model="value" class="input" type="search" :placeholder="placeholder" />
  </div>
</template>

<style scoped>
.search { position:relative; }
.hidden-label { position:absolute; inline-size:1px; block-size:1px; overflow:hidden; clip-path:inset(50%);
  white-space:nowrap; }
.icon { position:absolute; inset-inline-start:var(--space-4); inset-block-start:50%; translate:0 -50%;
  color:var(--text-tertiary); pointer-events:none; }
.input { inline-size:100%; min-block-size:var(--control-md); padding:var(--space-3) var(--space-4);
  padding-inline-start:var(--space-8); background:var(--bg-surface); border:1px solid var(--border-control);
  border-radius:var(--radius-md); font-size:var(--text-body); box-shadow:0 0 0 0 transparent;
  transition:border-color var(--dur-focus) ease-out,box-shadow var(--dur-focus) ease-out; }
.input::placeholder { color:var(--text-tertiary); }
.input:focus,.input:focus-visible { outline:2px solid transparent; outline-offset:0;
  border-color:var(--accent); box-shadow:0 0 0 1px var(--accent); }
</style>
