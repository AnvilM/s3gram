<template>
  <div class="actions">
    <slot />
  </div>
</template>

<style scoped>
.actions { display:flex; flex-wrap:wrap; justify-content:flex-end; gap:var(--space-2); }
@media (max-width:639px) { .actions > :deep(*) { flex:1; } }
</style>
