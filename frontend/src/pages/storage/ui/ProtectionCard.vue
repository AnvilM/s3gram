<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Chat } from '@/entities/pool'
import type { ChatCopies, CopyCount } from '@/entities/storage'
import { plural } from '@/shared/i18n'
import { MessageSquare } from '@/shared/icons'
import { UiBadge } from '@/shared/ui/badge'
import { UiCard } from '@/shared/ui/card'
import { ListRow } from '@/shared/ui/list-row'
import { UiMeter } from '@/shared/ui/meter'
import { protection } from '../model/view'

const props = defineProps<{ copies: CopyCount[]; chatCopies: ChatCopies[]; chats: Chat[] }>()
const { t } = useI18n()

const view = computed(() => protection(props.copies, props.chatCopies, props.chats))
</script>

<template>
  <UiCard as="section">
    <h2>{{ t('storage.protection.title') }}</h2>
    <p class="value">{{ view.value }}</p>
    <p class="text">{{ view.text }}</p>
    <UiMeter class="share" :value="view.percent" :max="100" :label="view.meterLabel" />
    <div v-if="view.chats.length">
      <ListRow
        v-for="chat in view.chats"
        :key="chat.id"
        :icon="MessageSquare"
        :title="chat.title"
        :subtitle="chat.subtitle"
      >
        <template #end>
          <!-- A badge appears only on a problem: a chat with every copy has no badge and no "fine" status. -->
          <UiBadge v-if="chat.missing > 0" tone="warning">
            {{ plural('storage.protection.missing', chat.missing) }}
          </UiBadge>
        </template>
      </ListRow>
    </div>
    <p v-else class="t-meta">{{ t('storage.protection.noChats') }}</p>
  </UiCard>
</template>

<style scoped>
h2 { margin-block-end:var(--space-3); }
.value { font-size:var(--text-h1); font-weight:600; line-height:1.25; font-variant-numeric:tabular-nums; }
.text { color:var(--text-secondary); }
.share { margin-block:var(--space-4); }
</style>
