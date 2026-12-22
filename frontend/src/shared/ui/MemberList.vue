<script setup lang="ts">
import type { Member } from '@/shared/api/types'
defineProps<{ title: string; empty: string; items: Member[] }>()
const tone = { ok: 'is-success', pending: 'is-info', dead: 'is-error' }
</script>
<template>
  <section class="stack">
    <h2>{{ title }}</h2>
    <p v-if="!items.length" class="card">{{ empty }}</p>
    <ul v-else class="list">
      <li v-for="item in items" :key="item.id" class="row">
        <div class="row-main">
          <div>{{ item.label || item.id }}</div>
          <div class="t-meta">{{ item.health_reason || `ID ${item.id}` }}</div>
        </div>
        <span class="badge" :class="tone[item.health]">{{ $t(`health.${item.health}`) }}</span>
      </li>
    </ul>
  </section>
</template>
