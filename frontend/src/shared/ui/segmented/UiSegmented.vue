<script setup lang="ts" generic="T extends string">
import { useId } from 'vue'

defineProps<{ options: { value: T; label: string }[]; label: string }>()
const model = defineModel<T>({ required: true })
const name = useId()
</script>

<template>
  <fieldset class="segmented" :aria-label="label">
    <label v-for="option in options" :key="option.value">
      <input v-model="model" type="radio" :name="name" :value="option.value" />
      <span>{{ option.label }}</span>
    </label>
  </fieldset>
</template>

<style scoped>
.segmented { display:flex; gap:var(--space-1); min-inline-size:0; padding:var(--space-1); margin:0; border:0;
  background:var(--bg-subtle); border-radius:var(--radius-full); }
.segmented label { flex:1; position:relative; cursor:pointer; }
.segmented input { position:absolute; opacity:0; }
.segmented span { display:grid; place-items:center; min-block-size:var(--control-sm);
  padding-inline:var(--space-4); border:2px solid transparent; border-radius:var(--radius-full);
  font-size:var(--text-label); font-weight:500; }
.segmented input:checked + span { background:var(--bg-surface); border-color:var(--text-primary); }
.segmented input:focus-visible + span { outline:3px solid var(--accent); outline-offset:2px; }
@media (max-width:439px) {
  .segmented { max-inline-size:100%; overflow-x:auto; }
  .segmented span { padding-inline:var(--space-2); font-size:var(--text-meta); white-space:nowrap; }
}
</style>
