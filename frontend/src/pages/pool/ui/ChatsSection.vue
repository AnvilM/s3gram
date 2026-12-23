<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { type Chat, chatName } from '@/entities/pool'
import { MessageSquare } from '@/shared/icons'
import { chatBadge } from '../model/entityView'
import type { PoolData } from '../model/usePoolData'
import EntityRow from './EntityRow.vue'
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
      <EntityRow
        v-for="row in group.rows"
        :key="row.id"
        :icon="MessageSquare"
        hue="teal"
        :title="row.title"
        :meta="row.meta"
        :badge="row.badge"
        @open="$emit('open', row.id)"
      />
    </ul>
    <p v-else class="t-meta">{{ t('pool.chats.none') }}</p>
  </SectionCard>
</template>
