<template>
  <span class="spinner" aria-hidden="true" />
</template>

<style scoped>
.spinner { inline-size:24px; block-size:24px; border-radius:50%;
  border:3px solid currentColor; border-inline-end-color:transparent;
  animation:spin .8s linear infinite; }
@keyframes spin { to { transform:rotate(360deg); } }
</style>
