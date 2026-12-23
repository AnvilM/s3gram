<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { botName, chatName } from '@/entities/pool'
import { ChevronDown, RefreshCw } from '@/shared/icons'
import { date, dateTime, number } from '@/shared/lib/format'
import { UiBadge } from '@/shared/ui/badge'
import { UiButton } from '@/shared/ui/button'
import { UiDialog } from '@/shared/ui/dialog'
import { UiSkeleton } from '@/shared/ui/skeleton'
import type { PairLimit } from '../api/types'
import { botBadge, chatBadge, linkOf, pairState } from '../model/entityView'
import type { Part } from '../model/part'
import { botsOfChat, chatsOfBot, inScheme } from '../model/scheme'
import type { PoolData } from '../model/usePoolData'
import type { Target } from '../model/usePoolDialogs'
import FigureRow from './FigureRow.vue'

const props = defineProps<{
  data: PoolData
  target: Target
  id: number
  placement: Part
  warnings: Part
  pairLimits: Part<PairLimit[]>
  checking: boolean
}>()
const emit = defineEmits<{ close: []; check: []; rename: []; remove: []; token: [] }>()
const { t } = useI18n()

const bot = computed(() =>
  props.target === 'bot' ? props.data.bots.find((item) => item.id === props.id) : undefined,
)
const chat = computed(() =>
  props.target === 'chat' ? props.data.chats.find((item) => item.id === props.id) : undefined,
)
const entity = computed(() => bot.value ?? chat.value)

const title = computed(() =>
  props.target === 'bot' ? botName(bot.value, props.id) : chatName(chat.value, props.id),
)
const badge = computed(() => {
  if (bot.value) return botBadge(bot.value, props.data)
  return chat.value && chatBadge(chat.value)
})
const needsToken = computed(
  () => bot.value?.health === 'dead' && bot.value.health_reason === 'unauthorized',
)

const outside = computed(
  () => !!props.data.placement && !inScheme(props.data.placement, props.target, props.id),
)
const pairs = computed(() => {
  const { placement, bots, chats, links } = props.data
  if (!placement) return []
  if (bot.value) {
    const own = bot.value
    return chatsOfBot(placement, own.id, chats).map((other) => ({
      id: other.id,
      name: chatName(other, other.id),
      ...pairState(own, other, linkOf(links, own.id, other.id)),
    }))
  }
  const own = chat.value
  if (!own) return []
  return botsOfChat(placement, own.id, bots).map((other) => ({
    id: other.id,
    name: botName(other, other.id),
    ...pairState(other, own, linkOf(links, other.id, own.id)),
  }))
})

/** The sends of the busiest pair of the entity. */
const sends = computed(() => {
  const all = props.pairLimits.data.value
  const first = all?.[0]
  if (!all || !first) return ''
  const own = all.filter((pair) => (bot.value ? pair.bot_id : pair.chat_id) === props.id)
  const busiest = own.sort((a, b) => b.sends_last_minute - a.sends_last_minute)[0]
  return t('pool.entity.sends', {
    sends: number(busiest?.sends_last_minute ?? 0),
    limit: number((busiest ?? first).limit_per_minute),
  })
})

function retryScheme() {
  props.placement.refetch()
  props.warnings.refetch()
}
</script>

<template>
  <UiDialog
    :open="true"
    tall
    :title="title"
    :close-label="t('pool.entity.close')"
    :busy="checking"
    @update:open="(open) => !open && emit('close')"
  >
    <div v-if="entity" class="stack">
      <div v-if="badge">
        <UiBadge :tone="badge.tone">{{ t(`pool.badge.${badge.key}`) }}</UiBadge>
      </div>

      <section>
        <p class="t-label">{{ t(bot ? 'pool.entity.botRights' : 'pool.entity.chatBots') }}</p>
        <template v-if="!data.placement">
          <div v-if="placement.error.value" class="note">
            <p>{{ t('pool.entity.schemeFailed') }}</p>
            <UiButton @click="retryScheme">
              <RefreshCw class="icon" aria-hidden="true" />
              {{ t('pool.error.retry') }}
            </UiButton>
          </div>
          <UiSkeleton v-else />
        </template>
        <div v-else-if="outside || !pairs.length" class="note">
          <p v-if="outside">{{ t(bot ? 'pool.entity.botOutside' : 'pool.entity.chatOutside') }}</p>
          <p v-else>{{ t(bot ? 'pool.entity.botNoChats' : 'pool.entity.chatNoBots') }}</p>
          <RouterLink class="settings" to="/settings">{{ t('pool.entity.openSettings') }}</RouterLink>
        </div>
        <ul v-else class="list">
          <FigureRow
            v-for="pair in pairs"
            :key="pair.id"
            :title="pair.name"
            :meta="t(`pool.pair.${pair.text}`)"
          >
            <UiBadge v-if="pair.badge" :tone="pair.badge.tone">
              {{ t(`pool.badge.${pair.badge.key}`) }}
            </UiBadge>
          </FigureRow>
        </ul>
      </section>

      <details class="more">
        <summary>
          <span class="t-label">{{ t('pool.entity.technical') }}</span>
          <ChevronDown class="icon icon-md" aria-hidden="true" />
        </summary>
        <div class="technical">
          <p>{{ t('pool.entity.id') }}: <code>{{ entity.id }}</code></p>
          <div v-if="bot">
            <UiButton size="sm" @click="emit('token')">{{ t('pool.entity.replaceToken') }}</UiButton>
          </div>
          <p class="t-meta">
            {{
              t('pool.entity.since', {
                added: date(entity.created_at),
                since: dateTime(entity.health_since),
              })
            }}
            {{ sends }}
          </p>
        </div>
      </details>
    </div>
    <slot />

    <template #actions>
      <UiButton class="action danger" variant="ghost" @click="!checking && emit('remove')">
        {{ t('pool.entity.delete') }}
      </UiButton>
      <UiButton class="action" variant="ghost" @click="!checking && emit('rename')">
        {{ t('pool.entity.rename') }}
      </UiButton>
      <UiButton v-if="needsToken" class="action" variant="primary" @click="emit('token')">
        {{ t('pool.entity.replaceToken') }}
      </UiButton>
      <UiButton
        v-else
        class="action"
        variant="primary"
        :loading="checking"
        :loading-label="t('pool.entity.check')"
        @click="emit('check')"
      >
        {{ t('pool.entity.check') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.stack { overflow-wrap:anywhere; }
.list { list-style:none; margin:0; padding:0; }
.note { display:flex; flex-direction:column; align-items:flex-start; gap:var(--space-3);
  padding-block-start:var(--space-2); }
.settings { display:inline-flex; align-items:center; min-block-size:var(--control-sm); }
.more { border-block-start:1px solid var(--border-subtle); }
.more summary { display:flex; align-items:center; justify-content:space-between; gap:var(--space-3);
  min-block-size:var(--control-md); cursor:pointer; list-style:none; }
.more summary::-webkit-details-marker { display:none; }
.more summary .icon { transition:transform var(--dur-base) var(--ease-out); }
.more[open] summary .icon { transform:rotate(180deg); }
.technical { display:flex; flex-direction:column; gap:var(--space-3); padding-block-end:var(--space-2); }
code { font-family:var(--font-mono); font-size:var(--text-meta); }
.action { min-inline-size:0; }
.btn.danger { color:var(--error-fg); }
@media (max-width:639px) {
  .btn.action { flex:1 1 auto; padding-inline:var(--space-2); font-size:var(--text-meta); }
}
</style>
