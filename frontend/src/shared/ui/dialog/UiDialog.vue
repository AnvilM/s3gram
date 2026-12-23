<script setup lang="ts">
import { onMounted, useId, useTemplateRef, watch } from 'vue'
import { X } from '@/shared/icons'
import { UiButton } from '@/shared/ui/button'

const props = defineProps<{
  title: string
  closeLabel: string
  busy?: boolean
  /** Constant height: the header and the actions stay, the body scrolls. */
  tall?: boolean
}>()
const open = defineModel<boolean>('open', { required: true })

const dialog = useTemplateRef('dialog')
const titleId = useId()

function sync() {
  const element = dialog.value
  if (!element || element.open === open.value) return
  if (open.value) element.showModal()
  else element.close()
}

watch(open, sync, { flush: 'post' })
onMounted(sync)

// The close event is late: a dialog that is open again stays so.
function onClose() {
  if (!dialog.value?.open) open.value = false
}

// The browser may skip `cancel` on a repeated Esc, so the key is stopped too.
function hold(event: Event) {
  if (props.busy) event.preventDefault()
}

function close() {
  if (!props.busy) open.value = false
}
</script>

<template>
  <dialog
    ref="dialog"
    class="dialog"
    :class="{ 'is-tall': tall }"
    :aria-labelledby="titleId"
    @cancel="hold"
    @keydown.esc="hold"
    @close="onClose"
  >
    <div class="head">
      <h3 :id="titleId">{{ title }}</h3>
      <UiButton
        variant="ghost"
        size="sm"
        icon-only
        :aria-label="closeLabel"
        :title="closeLabel"
        @click="close"
      >
        <X class="icon icon-md" aria-hidden="true" />
      </UiButton>
    </div>
    <div v-if="tall" class="body"><slot /></div>
    <slot v-else />
    <div v-if="$slots.actions" class="actions"><slot name="actions" /></div>
  </dialog>
</template>

<style scoped>
.dialog { inline-size:min(520px,100% - 2 * var(--space-4)); max-block-size:92dvh; overflow:auto; margin:auto;
  padding:var(--space-6); border:1px solid var(--border-subtle); border-radius:var(--radius-2xl);
  background:var(--bg-surface); color:var(--text-primary); box-shadow:var(--shadow-modal); }
.dialog::backdrop { background:var(--scrim); }
.dialog[open] { animation:pop var(--dur-base) var(--ease-out); }
.head { display:flex; align-items:center; justify-content:space-between; gap:var(--space-3);
  margin-block-end:var(--space-4); }
.head h3 { min-inline-size:0; overflow-wrap:anywhere; }
.dialog.is-tall { block-size:min(40rem,92dvh); overflow:hidden; }
.dialog.is-tall[open] { display:flex; flex-direction:column; }
.is-tall .head { flex:none; }
.body { flex:1; min-block-size:0; overflow-y:auto; scrollbar-gutter:stable;
  margin-inline:calc(-1 * var(--space-1)); padding-inline:var(--space-1); }
.actions { display:flex; flex:none; flex-wrap:nowrap; justify-content:flex-end; gap:var(--space-2);
  margin-block-start:var(--space-4); }
@media (max-width:639px) {
  .dialog { inline-size:100%; max-inline-size:100%; margin:auto 0 0;
    border-radius:var(--radius-2xl) var(--radius-2xl) 0 0;
    padding-block-end:calc(var(--space-5) + env(safe-area-inset-bottom)); }
  .dialog[open] { animation:sheet var(--dur-slow) var(--ease-out); }
  .dialog.is-tall { block-size:92dvh; padding-inline:var(--space-4); }
  .actions { gap:var(--space-1); }
}
/* The scrollbar lives in the dialog padding, clear of the rounded corners. */
@media (hover:hover) and (pointer:fine) {
  .dialog::-webkit-scrollbar-track { margin-block:var(--radius-2xl); }
  .body { margin-inline-end:calc(-1 * var(--space-3));
    padding-inline-end:calc(var(--space-3) - var(--scrollbar-size)); }
}
@keyframes pop { from { opacity:0; transform:scale(.96); } }
@keyframes sheet { from { transform:translateY(100%); } }
</style>
