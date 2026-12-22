<script setup lang="ts">
import { useSidebarFold } from '../model/useSidebarFold'
import SideNav from './SideNav.vue'

const collapsed = useSidebarFold()
</script>

<template>
  <div class="app" :class="{ 'is-collapsed': collapsed }">
    <SideNav />
    <main id="main" class="main" tabindex="-1">
      <slot />
    </main>
  </div>
</template>

<style scoped>
.app { display:grid; grid-template-columns:264px minmax(0,1fr); min-block-size:100vh;
  min-block-size:100dvh; transition:grid-template-columns var(--dur-base) var(--ease-out); }
.main { inline-size:100%; max-inline-size:calc(var(--w-wide) + 2 * var(--gutter)); margin-inline:auto;
  padding:var(--space-7) var(--gutter); display:flex; flex-direction:column; gap:var(--space-6); }
@media (min-width:640px) { .app.is-collapsed { grid-template-columns:84px minmax(0,1fr); } }
@media (max-width:639px) {
  .app { display:block; }
  .main { padding-block-end:calc(104px + env(safe-area-inset-bottom)); }
}
</style>
