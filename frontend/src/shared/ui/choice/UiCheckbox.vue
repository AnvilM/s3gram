<script setup lang="ts">
import { useTemplateRef } from 'vue'

// Attributes (aria-invalid, events) go to the input.
defineOptions({ inheritAttrs: false })

const checked = defineModel<boolean>({ required: true })
const input = useTemplateRef('input')
defineExpose({ focus: () => input.value?.focus() })
</script>

<template>
  <label class="choice">
    <input ref="input" v-model="checked" v-bind="$attrs" type="checkbox" />
    <slot />
  </label>
</template>

<style scoped>
.choice { display:flex; align-items:center; gap:var(--space-3); min-block-size:var(--control-sm); cursor:pointer; }
input { inline-size:24px; block-size:24px; margin:0; flex:none; accent-color:var(--accent); }
</style>
