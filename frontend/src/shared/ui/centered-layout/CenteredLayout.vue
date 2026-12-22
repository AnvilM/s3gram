<template>
  <div class="page">
    <slot name="header" />
    <main id="main" class="container is-narrow center" tabindex="-1">
      <slot />
    </main>
  </div>
</template>
