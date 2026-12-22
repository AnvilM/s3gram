<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { severityIcon } from '@/shared/ui/badge'
import { UiButton } from '@/shared/ui/button'
import { UiCard } from '@/shared/ui/card'
import { IconTile } from '@/shared/ui/icon-tile'
import type { Notice, NoticeAction } from '../model/notices'
import { noticeText, noticeTitle } from '../model/text'

const props = defineProps<{ notice?: Notice }>()
defineEmits<{ act: [action: NoticeAction] }>()
const { t } = useI18n()

const severity = computed(() => props.notice?.severity ?? 'success')
</script>

<template>
  <UiCard as="section" class="hero" :class="`is-${severity}`" aria-live="polite">
    <IconTile class="hero-tile" size="lg">
      <component :is="severityIcon[severity]" class="icon icon-lg" />
    </IconTile>
    <div class="body">
      <h2>{{ notice ? noticeTitle(notice) : t('home.ok.title') }}</h2>
      <p>{{ notice ? noticeText(notice) : t('home.ok.text') }}</p>
    </div>
    <UiButton v-if="notice?.action" variant="primary" @click="$emit('act', notice.action)">
      {{ t(`home.action.${notice.action}`) }}
    </UiButton>
  </UiCard>
</template>

<style scoped>
.hero { display:flex; flex-wrap:wrap; align-items:center; gap:var(--space-5); }
.body { flex:1; min-inline-size:220px; overflow-wrap:anywhere; }
.body p { max-inline-size:60ch; color:var(--text-secondary); }
.hero .hero-tile { background:var(--bg-surface); }
.hero.is-error { background:var(--error-bg); }
.hero.is-warning { background:var(--warning-bg); }
.hero.is-info { background:var(--info-bg); }
.hero.is-success { background:var(--success-bg); }
.hero.is-error .hero-tile { color:var(--error-fg); }
.hero.is-warning .hero-tile { color:var(--warning-fg); }
.hero.is-info .hero-tile { color:var(--info-fg); }
.hero.is-success .hero-tile { color:var(--success-fg); }
</style>
