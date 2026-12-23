<script setup lang="ts">
const props = defineProps<{ checked: boolean; busy?: boolean }>()
const emit = defineEmits<{ change: [checked: boolean] }>()

// The state is owned by the parent: the wanted value is reported, the shown one stays.
function onChange(event: Event) {
  const input = event.target as HTMLInputElement
  const wanted = input.checked
  input.checked = props.checked
  if (!props.busy) emit('change', wanted)
}
</script>

<template>
  <label class="choice">
    <slot />
    <input
      type="checkbox"
      role="switch"
      class="switch"
      :checked="checked"
      :aria-busy="busy || undefined"
      :aria-disabled="busy || undefined"
      @change="onChange"
    />
  </label>
</template>

<style scoped>
.choice { display:flex; align-items:center; justify-content:space-between; gap:var(--space-3);
  min-block-size:var(--control-sm); cursor:pointer; }
.switch { appearance:none; position:relative; inline-size:52px; block-size:32px; margin:0; flex:none;
  border-radius:var(--radius-full); background:var(--border-control); cursor:pointer; }
.switch::after { content:""; position:absolute; inset-block-start:4px; inset-inline-start:4px;
  inline-size:24px; block-size:24px; border-radius:50%; background:var(--bg-surface);
  transition:transform var(--dur-base) var(--ease-out); }
.switch:checked { background:var(--accent); }
.switch:checked::after { transform:translateX(20px); }
[dir="rtl"] .switch:checked::after { transform:translateX(-20px); }
</style>
