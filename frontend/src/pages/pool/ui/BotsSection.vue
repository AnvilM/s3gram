<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { botName } from '@/entities/pool'
import { Bot } from '@/shared/icons'
import { UiBadge } from '@/shared/ui/badge'
import { RowButton } from '@/shared/ui/list-row'
import { botBadge } from '../model/entityView'
import type { PoolData } from '../model/usePoolData'
import SectionCard from './SectionCard.vue'

const props = defineProps<{ data: PoolData }>()
defineEmits<{ open: [id: number] }>()
const { t } = useI18n()

const rows = computed(() =>
  props.data.bots.map((bot) => ({
    id: bot.id,
    title: botName(bot, bot.id),
    meta: bot.label && bot.username ? `@${bot.username}` : `${t('pool.entity.id')} ${bot.id}`,
    badge: botBadge(bot, props.data),
  })),
)
</script>

<template>
  <SectionCard :title="t('pool.bots.title')" :hint="t('pool.bots.hint')">
    <ul v-if="rows.length">
      <RowButton
        v-for="row in rows"
        :key="row.id"
        :icon="Bot"
        hue="violet"
        :title="row.title"
        :meta="row.meta"
        @open="$emit('open', row.id)"
      >
        <template v-if="row.badge" #badge>
          <UiBadge :tone="row.badge.tone">{{ t(`pool.badge.${row.badge.key}`) }}</UiBadge>
        </template>
      </RowButton>
    </ul>
    <p v-else class="t-meta">{{ t('pool.bots.none') }}</p>
  </SectionCard>
</template>
