<template>
  <span class="tile" aria-hidden="true">
    <slot />
  </span>
</template>

<style scoped>
.tile { display:inline-grid; place-items:center; flex:none;
  inline-size:var(--control-sm); block-size:var(--control-sm); border-radius:var(--radius-md);
  background:var(--bg-subtle); color:var(--text-primary); }
</style>
