<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { botName, chatName } from '@/entities/pool'
import { Bot, MessageSquare } from '@/shared/icons'
import { UiBadge } from '@/shared/ui/badge'
import { UiCard } from '@/shared/ui/card'
import { ListRow } from '@/shared/ui/list-row'
import type { Slot, Slots } from '../model/effects'
import { counted } from '../model/text'
import type { StatusData } from '../model/useStatusData'

const props = defineProps<{ data: StatusData; slots: Slots }>()
const { t } = useI18n()

const badge = (slot: Slot | undefined, healthy: 'working' | 'available') => ({
  tone: slot?.level ?? ('success' as const),
  text: slot?.value ?? t(`home.badge.${healthy}`),
})

const rows = computed(() => {
  const bots = [...(props.data.bots ?? [])]
    .sort((a, b) => a.id - b.id)
    .map((bot) => ({
      key: `bot:${bot.id}`,
      icon: Bot,
      hue: 'violet' as const,
      title: botName(bot, bot.id),
      subtitle: t('home.pool.bot', {
        chats: counted('chats', (props.data.links ?? []).filter((link) => link.bot_id === bot.id).length),
      }),
      badge: badge(props.slots[`bot:${bot.id}`] ?? props.slots['bot:*'], 'working'),
    }))
  const chats = [...(props.data.chats ?? [])]
    .sort((a, b) => a.id - b.id)
    .map((chat) => ({
      key: `chat:${chat.id}`,
      icon: MessageSquare,
      hue: 'teal' as const,
      title: chatName(chat, chat.id),
      subtitle: t(`home.pool.${chat.type}`),
      badge: badge(props.slots[`chat:${chat.id}`] ?? props.slots['chat:*'], 'available'),
    }))
  return [...bots, ...chats]
})
</script>

<template>
  <UiCard as="section">
    <h2>{{ t('home.pool.title') }}</h2>
    <div v-if="rows.length">
      <ListRow
        v-for="row in rows"
        :key="row.key"
        :icon="row.icon"
        :hue="row.hue"
        :title="row.title"
        :subtitle="row.subtitle"
      >
        <template #end>
          <UiBadge :tone="row.badge.tone">{{ row.badge.text }}</UiBadge>
        </template>
      </ListRow>
    </div>
    <p v-else class="t-meta">{{ t('home.pool.noData') }}</p>
  </UiCard>
</template>

<style scoped>
h2 { margin-block-end:var(--space-4); }
</style>
