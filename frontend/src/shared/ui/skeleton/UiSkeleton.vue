<template>
  <div class="skeleton" aria-hidden="true" />
</template>

<style scoped>
.skeleton { position:relative; overflow:hidden; inline-size:100%; block-size:6rem;
  background:var(--bg-subtle); border-radius:var(--radius-lg); }
.skeleton::after { content:""; position:absolute; inset:0; transform:translateX(-100%);
  background:linear-gradient(90deg,transparent,var(--bg-hover),transparent);
  animation:shimmer 1.4s infinite; }
@keyframes shimmer { to { transform:translateX(100%); } }
</style>
