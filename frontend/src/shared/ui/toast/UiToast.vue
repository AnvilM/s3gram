<script setup lang="ts">
import { useElementHover, useFocusWithin } from '@vueuse/core'
import { computed, useTemplateRef, watch } from 'vue'
import { CircleAlert, CircleCheck } from '@/shared/icons'

const LIFETIME_MS = 5000

defineProps<{ tone: 'success' | 'error'; message: string }>()
const emit = defineEmits<{ close: [] }>()

const root = useTemplateRef<HTMLElement>('root')
const hovered = useElementHover(root)
const { focused } = useFocusWithin(root)
const paused = computed(() => hovered.value || focused.value)

// The time under the pointer or in focus does not count.
let remaining = LIFETIME_MS
watch(
  paused,
  (isPaused, _previous, onCleanup) => {
    if (isPaused) return
    const startedAt = Date.now()
    const timer = setTimeout(() => emit('close'), remaining)
    onCleanup(() => {
      clearTimeout(timer)
      remaining -= Date.now() - startedAt
    })
  },
  { immediate: true },
)
</script>

<template>
  <div ref="root" class="toast" :class="`is-${tone}`" role="status" tabindex="0">
    <component :is="tone === 'error' ? CircleAlert : CircleCheck" class="icon" aria-hidden="true" />
    <span>{{ message }}</span>
  </div>
</template>

<style scoped>
.toast { position:fixed; z-index:var(--z-toast); inset-inline:var(--space-4);
  inset-block-end:var(--space-9); inline-size:fit-content; max-inline-size:90vw; margin-inline:auto;
  display:flex; align-items:center; gap:var(--space-2); padding:var(--space-4) var(--space-5);
  background:var(--bg-surface); border-radius:var(--radius-lg);
  box-shadow:var(--shadow-float); animation:toast var(--dur-base) var(--ease-out); }
.toast.is-error { background:var(--error-bg); color:var(--error-fg); }
@keyframes toast { from { opacity:0; transform:translateY(12px); } }
</style>
