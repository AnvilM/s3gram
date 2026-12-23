<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { botName } from '@/entities/pool'
import { Bot } from '@/shared/icons'
import { botBadge } from '../model/entityView'
import type { PoolData } from '../model/usePoolData'
import EntityRow from './EntityRow.vue'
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
      <EntityRow
        v-for="row in rows"
        :key="row.id"
        :icon="Bot"
        hue="violet"
        :title="row.title"
        :meta="row.meta"
        :badge="row.badge"
        @open="$emit('open', row.id)"
      />
    </ul>
    <p v-else class="t-meta">{{ t('pool.bots.none') }}</p>
  </SectionCard>
</template>
