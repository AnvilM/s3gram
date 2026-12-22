<script setup lang="ts">
import { AppBrand } from '@/shared/ui/brand'
import { CenteredLayout } from '@/shared/ui/centered-layout'
import { PageHeader } from '@/shared/ui/page-header'
import LoginForm from './LoginForm.vue'
</script>

<template>
  <CenteredLayout>
    <template #header>
      <PageHeader><AppBrand /></PageHeader>
    </template>
    <LoginForm />
  </CenteredLayout>
</template>
