<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { type Chat, chatName } from '@/entities/pool'
import { MessageSquare } from '@/shared/icons'
import { UiBadge } from '@/shared/ui/badge'
import { RowButton } from '@/shared/ui/list-row'
import { chatBadge } from '../model/entityView'
import type { PoolData } from '../model/usePoolData'
import SectionCard from './SectionCard.vue'

const props = defineProps<{ data: PoolData }>()
defineEmits<{ open: [id: number] }>()
const { t } = useI18n()

const TYPES: Chat['type'][] = ['inbox', 'storage']

const groups = computed(() =>
  TYPES.map((type) => ({
    type,
    rows: props.data.chats
      .filter((chat) => chat.type === type)
      .map((chat) => ({
        id: chat.id,
        title: chatName(chat, chat.id),
        meta: String(chat.id),
        badge: chatBadge(chat),
      })),
  })),
)
</script>

<template>
  <SectionCard
    v-for="group in groups"
    :key="group.type"
    :title="t(`pool.chats.${group.type}`)"
    :hint="t(`pool.chats.${group.type}Hint`)"
  >
    <ul v-if="group.rows.length">
      <RowButton
        v-for="row in group.rows"
        :key="row.id"
        :icon="MessageSquare"
        hue="teal"
        :title="row.title"
        :meta="row.meta"
        @open="$emit('open', row.id)"
      >
        <template v-if="row.badge" #badge>
          <UiBadge :tone="row.badge.tone">{{ t(`pool.badge.${row.badge.key}`) }}</UiBadge>
        </template>
      </RowButton>
    </ul>
    <p v-else class="t-meta">{{ t('pool.chats.none') }}</p>
  </SectionCard>
</template>
