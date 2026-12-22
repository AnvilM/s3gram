<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { severityIcon, UiBadge } from '@/shared/ui/badge'
import { UiButton } from '@/shared/ui/button'
import { UiCard } from '@/shared/ui/card'
import { ListRow } from '@/shared/ui/list-row'
import type { Notice, NoticeAction } from '../model/notices'
import { noticeText, noticeTitle } from '../model/text'

/** The notices that follow the one of the hero. */
defineProps<{ notices: Notice[] }>()
defineEmits<{ act: [action: NoticeAction] }>()
const { t } = useI18n()
</script>

<template>
  <UiCard as="section" class="notices">
    <h2>{{ t('home.more', { n: notices.length }) }}</h2>
    <div>
      <ListRow
        v-for="notice in notices"
        :key="notice.key"
        :icon="severityIcon[notice.severity]"
        :title="noticeTitle(notice)"
        :subtitle="noticeText(notice)"
      >
        <template #end>
          <UiBadge :tone="notice.severity">{{ t(`home.level.${notice.severity}`) }}</UiBadge>
          <UiButton v-if="notice.action" variant="ghost" @click="$emit('act', notice.action)">
            {{ t(`home.action.${notice.action}`) }}
          </UiButton>
        </template>
      </ListRow>
    </div>
  </UiCard>
</template>

<style scoped>
h2 { margin-block-end:var(--space-4); }
.notices :deep(.row) { flex-wrap:wrap; }
.notices :deep(.row-main) { min-inline-size:220px; }
</style>
