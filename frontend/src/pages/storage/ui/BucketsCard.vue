<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Bucket } from '@/entities/bucket'
import { UiCard } from '@/shared/ui/card'
import { UiDisclosure } from '@/shared/ui/disclosure'
import { bucketViews } from '../model/view'
import BucketRow from './BucketRow.vue'

const props = defineProps<{ buckets: Bucket[] }>()
const { t } = useI18n()

const view = computed(() => bucketViews(props.buckets))
</script>

<template>
  <UiCard as="section">
    <h2>{{ t('storage.buckets.title') }}</h2>
    <template v-if="view.visible.length">
      <div>
        <BucketRow v-for="bucket in view.visible" :key="bucket.name" :bucket="bucket" />
      </div>
      <UiDisclosure v-if="view.rest.length" plain :title="view.moreTitle">
        <div>
          <BucketRow v-for="bucket in view.rest" :key="bucket.name" :bucket="bucket" />
        </div>
      </UiDisclosure>
    </template>
    <p v-else class="t-meta">{{ t('storage.buckets.empty') }}</p>
  </UiCard>
</template>

<style scoped>
h2 { margin-block-end:var(--space-3); }
</style>
