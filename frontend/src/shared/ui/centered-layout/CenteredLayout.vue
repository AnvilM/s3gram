<template>
  <div class="page">
    <slot name="header" />
    <main id="main" class="container is-narrow center" tabindex="-1">
      <slot />
    </main>
  </div>
</template>

<style scoped>
.page { display:flex; flex-direction:column; min-block-size:100vh; min-block-size:100dvh; }
/* The bottom padding offsets the header, so the content is centred in the window. */
.center { flex:1; display:flex; flex-direction:column; justify-content:center;
  padding-block:var(--space-6) calc(var(--space-6) + 4.5rem); }
</style>
