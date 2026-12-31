<script setup lang="ts">
import { useIntervalFn, useNow } from '@vueuse/core'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { botName, chatName } from '@/entities/pool'
import { bytes, number } from '@/shared/lib/format'
import { UiBadge } from '@/shared/ui/badge'
import { UiMeter } from '@/shared/ui/meter'
import type { BotLimit, CacheUsage, PairLimit } from '../api/types'
import type { Part } from '../model/part'
import type { PoolData } from '../model/usePoolData'
import FigureRow from './FigureRow.vue'
import PartState from './PartState.vue'
import SectionCard from './SectionCard.vue'

const props = defineProps<{
  data: PoolData
  pairLimits: Part<PairLimit[]>
  botLimits: Part<BotLimit[]>
  cache: Part<CacheUsage>
}>()
const { t } = useI18n()
const now = useNow({ scheduler: (cb) => useIntervalFn(cb, 1000) })

/** The pairs of registered entities that have sent in the last minute or have to wait. */
const sends = computed(() => {
  const blocked = new Map(
    props.botLimits.data.value?.map((limit): [number, string | null] => [
      limit.bot_id,
      limit.blocked_until,
    ]),
  )
  return (props.pairLimits.data.value ?? [])
    .flatMap((pair) => {
      const bot = props.data.bots.find((item) => item.id === pair.bot_id)
      const chat = props.data.chats.find((item) => item.id === pair.chat_id)
      if (!bot || !chat) return []
      const until = Math.max(
        Date.parse(pair.available_at),
        Date.parse(blocked.get(pair.bot_id) ?? pair.available_at),
      )
      const wait = Math.max(0, Math.ceil((until - now.value.getTime()) / 1000))
      if (!pair.sends_last_minute && !wait) return []
      return [{ ...pair, wait, bot: botName(bot, bot.id), chat: chatName(chat, chat.id) }]
    })
    .sort(
      (a, b) =>
        b.sends_last_minute - a.sends_last_minute || a.bot_id - b.bot_id || a.chat_id - b.chat_id,
    )
})

/** One entry per bot with its chats; the bot with the busiest pair comes first. */
const senders = computed(() => {
  const byBot = new Map<number, { id: number; name: string; chats: typeof sends.value }>()
  for (const row of sends.value) {
    const sender = byBot.get(row.bot_id)
    if (sender) sender.chats.push(row)
    else byBot.set(row.bot_id, { id: row.bot_id, name: row.bot, chats: [row] })
  }
  return [...byBot.values()]
})

const usage = computed(() => props.cache.data.value)
</script>

<template>
  <SectionCard :title="t('pool.load.sends')" :hint="t('pool.load.sendsHint')">
    <PartState :parts="[pairLimits, botLimits]">
      <ul v-if="senders.length">
        <li v-for="bot in senders" :key="bot.id" class="bot">
          <p class="row-title">{{ bot.name }}</p>
          <ul>
            <li v-for="row in bot.chats" :key="row.chat_id" class="row">
              <div class="row-main">
                <p class="t-meta">{{ t('pool.load.toChat', { chat: row.chat }) }}</p>
                <UiMeter
                  class="meter-space"
                  :value="row.sends_last_minute"
                  :max="row.limit_per_minute"
                  :label="
                    t('pool.load.meter', {
                      bot: bot.name,
                      chat: row.chat,
                      sends: row.sends_last_minute,
                      limit: row.limit_per_minute,
                    })
                  "
                  limit
                />
                <p class="t-meta figures">
                  {{
                    t('pool.load.perMinute', {
                      sends: row.sends_last_minute,
                      limit: row.limit_per_minute,
                    })
                  }}
                </p>
              </div>
              <UiBadge v-if="row.wait > 0" tone="warning">
                {{ t('pool.load.in', { n: row.wait }) }}
              </UiBadge>
              <span v-else class="t-meta">{{ t('pool.load.now') }}</span>
            </li>
          </ul>
        </li>
      </ul>
      <p v-else class="t-meta">{{ t('pool.load.none') }}</p>
    </PartState>
  </SectionCard>
  <SectionCard :title="t('pool.load.cache')" :hint="t('pool.load.cacheHint')">
    <PartState :parts="[cache]">
      <template v-if="usage">
        <div>
          <p class="used">
            {{
              t('pool.load.cacheUsed', {
                used: bytes(usage.used_bytes),
                max: bytes(usage.max_bytes),
              })
            }}
          </p>
          <UiMeter
            class="meter-space"
            :value="usage.used_bytes"
            :max="usage.max_bytes"
            :label="t('pool.load.cacheMeter')"
          />
        </div>
        <ul>
          <FigureRow :title="t('pool.load.cacheFiles')">{{ number(usage.files) }}</FigureRow>
          <FigureRow :title="t('pool.load.cacheDownloads')">
            {{ number(usage.downloads_in_flight) }}
          </FigureRow>
        </ul>
      </template>
    </PartState>
  </SectionCard>
</template>

<style scoped>
.row { display:flex; align-items:center; gap:var(--space-4); padding-block:var(--space-3); }
.bot { padding-block:var(--space-3); overflow-wrap:anywhere; }
.bot + .bot { border-block-start:1px solid var(--border-subtle); }
.row-main { flex:1; min-inline-size:0; overflow-wrap:anywhere; }
.row-main p { line-height:1.4; }
.row-title,.used { font-weight:500; }
.used,.figures { font-variant-numeric:tabular-nums; }
.meter-space { margin-block:var(--space-2); }
@media (max-width:639px) {
  .row { flex-wrap:wrap; row-gap:var(--space-2); }
  .row-main { flex-basis:100%; }
}
</style>
