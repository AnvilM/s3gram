<script setup lang="ts">
import { useElementHover, useFocusWithin } from '@vueuse/core'
import { computed, useTemplateRef, watch } from 'vue'
import { CircleAlert, CircleCheck } from '@/shared/icons'
import { UiButton } from '@/shared/ui/button'

const LIFETIME_MS = 5000
const ACTION_LIFETIME_MS = 8000

const props = defineProps<{
  tone: 'success' | 'error'
  message: string
  actionLabel?: string
  actionLoading?: boolean
}>()
const emit = defineEmits<{ close: []; action: [] }>()

const root = useTemplateRef<HTMLElement>('root')
const hovered = useElementHover(root)
const { focused } = useFocusWithin(root)
const paused = computed(() => hovered.value || focused.value || !!props.actionLoading)

// The time under the pointer or in focus does not count.
let remaining = props.actionLabel ? ACTION_LIFETIME_MS : LIFETIME_MS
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
    <UiButton
      v-if="actionLabel"
      variant="ghost"
      size="sm"
      :loading="actionLoading"
      :loading-label="actionLabel"
      @click="emit('action')"
    >
      {{ actionLabel }}
    </UiButton>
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
