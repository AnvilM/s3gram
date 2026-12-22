<template>
  <header class="header">
    <slot />
  </header>
</template>

<style scoped>
.header { display:flex; align-items:center; min-block-size:4.5rem; padding:var(--space-3) var(--gutter); }
</style>
