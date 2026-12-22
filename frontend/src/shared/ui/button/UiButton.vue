<script setup lang="ts">
import { UiSpinner } from '@/shared/ui/spinner'

const {
  variant = 'secondary',
  size = 'md',
  type = 'button',
} = defineProps<{
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger'
  size?: 'sm' | 'md' | 'lg'
  type?: 'button' | 'submit'
  block?: boolean
  iconOnly?: boolean
  loading?: boolean
  /** Accessible name while the spinner replaces the label. */
  loadingLabel?: string
  /** Renders a link that looks like a button. */
  href?: string
}>()
</script>

<template>
  <component
    :is="href ? 'a' : 'button'"
    :href="href"
    :type="href ? undefined : type"
    class="btn"
    :class="[
      `btn-${variant}`,
      { 'btn-sm': size === 'sm', 'btn-lg': size === 'lg', 'btn-block': block, 'btn-icon': iconOnly },
    ]"
    :aria-busy="loading || undefined"
    :aria-label="loading ? loadingLabel : undefined"
  >
    <UiSpinner v-if="loading" />
    <slot v-else />
  </component>
</template>

<style scoped>
.btn { display:inline-flex; align-items:center; justify-content:center; gap:var(--space-2);
  min-block-size:var(--control-md); padding:var(--space-2) var(--space-5);
  border:1px solid transparent; border-radius:var(--radius-full); background:transparent;
  font-size:var(--text-label); font-weight:500; line-height:1.3; text-decoration:none;
  color:var(--text-primary); cursor:pointer;
  transition:transform var(--dur-fast), opacity var(--dur-fast), background-color var(--dur-fast); }
.btn:active { transform:scale(.97); }
.btn-sm { min-block-size:var(--control-sm); padding-inline:var(--space-4); }
.btn-lg { min-block-size:var(--control-lg); padding-inline:var(--space-6); font-size:var(--text-body); }
.btn-block { inline-size:100%; }
.btn-icon { inline-size:var(--control-md); padding:0; }
.btn-icon.btn-sm { inline-size:var(--control-sm); }
.btn-primary { background:var(--action-bg); color:var(--action-fg); }
.btn-secondary { background:var(--bg-surface); border-color:var(--border-control); }
.btn-danger { background:var(--danger-bg); color:var(--danger-fg); }
.btn:disabled,.btn[aria-disabled="true"] { opacity:.45; cursor:not-allowed; transform:none; }
@media (hover:hover) {
  .btn-primary:not(:disabled):hover,.btn-danger:not(:disabled):hover { opacity:.88; }
  .btn-secondary:not(:disabled):hover,.btn-ghost:not(:disabled):hover { background:var(--bg-hover); }
}
</style>
