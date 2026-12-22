<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import { errorText } from '@/shared/api/client'
defineProps<{ pending: boolean; error: unknown }>()
defineEmits<{ retry: [] }>()
</script>
<template>
  <div v-if="pending" class="stack" aria-busy="true"><div v-for="n in 3" :key="n" class="skeleton" style="block-size: 4.5rem" /></div>
  <div v-else-if="error" class="card state" role="alert">
    <CircleAlert class="icon-lg" />
    <h2 class="t-h3">{{ $t('loadError') }}</h2>
    <p>{{ errorText(error) ?? $t('checkConnection') }}</p>
    <button type="button" class="btn btn-secondary" @click="$emit('retry')">{{ $t('retry') }}</button>
  </div>
  <slot v-else />
</template>
