<script setup lang="ts">
import { computed, useId, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { botName, chatName } from '@/entities/pool'
import { api } from '@/shared/api'
import { KeyRound, RefreshCw } from '@/shared/icons'
import { date, dateTime, number } from '@/shared/lib/format'
import { UiBadge } from '@/shared/ui/badge'
import { UiButton } from '@/shared/ui/button'
import { UiCopyField } from '@/shared/ui/copy-field'
import { UiDialog } from '@/shared/ui/dialog'
import { UiDisclosure } from '@/shared/ui/disclosure'
import { UiSkeleton } from '@/shared/ui/skeleton'
import { FieldMessage, TextField } from '@/shared/ui/text-field'
import type { PairLimit } from '../api/types'
import { botBadge, chatBadge, linkOf, pairState } from '../model/entityView'
import { labelRule, useField } from '../model/field'
import type { Part } from '../model/part'
import { botsOfChat, chatsOfBot, inScheme } from '../model/scheme'
import { useForm } from '../model/useForm'
import { CHANGE_TIMEOUT_MS, type PoolActions } from '../model/usePoolActions'
import type { PoolData } from '../model/usePoolData'
import type { Target } from '../model/dialogs'
import FigureRow from './FigureRow.vue'

const props = defineProps<{
  data: PoolData
  target: Target
  id: number
  placement: Part
  warnings: Part
  pairLimits: Part<PairLimit[]>
  checking: boolean
  actions: PoolActions
}>()
const emit = defineEmits<{ close: []; check: []; remove: []; token: []; copied: [ok: boolean] }>()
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

// Filled once: neither polling nor a check overwrites what is typed.
const nameInput = useTemplateRef('nameInput')
const label = useField(labelRule, entity.value?.label ?? '')
const { send, busy: saving, problem } = useForm('rename', props.actions, { label }, () =>
  nameInput.value?.focus(),
)
const { value: name, error: nameError } = label
const formId = useId()
const blocked = computed(() => props.checking || saving.value)

function save() {
  if (blocked.value) return
  const next = name.value.trim()
  if (next === entity.value?.label) return emit('close')
  send(() =>
    api(`/pool/${props.target}s/${props.id}`, {
      method: 'PATCH',
      body: { label: next },
      timeout: CHANGE_TIMEOUT_MS,
    }),
  )
}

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
    :busy="blocked"
    @update:open="(open) => !open && emit('close')"
  >
    <div v-if="entity" class="stack">
      <div v-if="badge">
        <UiBadge :tone="badge.tone">{{ t(`pool.badge.${badge.key}`) }}</UiBadge>
      </div>

      <form :id="formId" novalidate @submit.prevent="save">
        <TextField
          ref="nameInput"
          v-model="name"
          :label="t('pool.form.label')"
          :error="nameError && t(`pool.form.${nameError}`)"
          autocomplete="off"
          @blur="label.check()"
        />
      </form>

      <section v-if="!data.placement || (!outside && pairs.length)">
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

      <UiDisclosure :title="t('pool.entity.technical')">
        <UiCopyField
          :caption="t(bot ? 'pool.copy.botId' : 'pool.copy.chatId')"
          :value="String(entity.id)"
          @copied="(ok) => emit('copied', ok)"
        />
        <UiCopyField
          v-if="bot?.username"
          :caption="t('pool.copy.username')"
          :value="`@${bot.username}`"
          @copied="(ok) => emit('copied', ok)"
        />
        <UiButton
          block
          :loading="checking"
          :loading-label="t('pool.entity.check')"
          @click="!blocked && emit('check')"
        >
          <RefreshCw class="icon" aria-hidden="true" />
          {{ t('pool.entity.check') }}
        </UiButton>
        <UiButton v-if="bot" block @click="!blocked && emit('token')">
          <KeyRound class="icon" aria-hidden="true" />
          {{ t('pool.entity.replaceToken') }}
        </UiButton>
        <p class="t-meta">
          {{
            t('pool.entity.since', {
              added: date(entity.created_at),
              since: dateTime(entity.health_since),
            })
          }}
          {{ sends }}
        </p>
      </UiDisclosure>

      <FieldMessage
        v-if="problem"
        role="alert"
        :error="t(`pool.form.${problem.key}`, problem.params ?? {})"
      />
    </div>
    <slot />

    <template #actions>
      <UiButton class="action danger" variant="ghost" @click="!blocked && emit('remove')">
        {{ t('pool.entity.delete') }}
      </UiButton>
      <UiButton class="action" variant="ghost" @click="!blocked && emit('close')">
        {{ t('pool.form.cancel') }}
      </UiButton>
      <UiButton
        class="action"
        type="submit"
        variant="primary"
        :form="formId"
        :loading="saving"
        :loading-label="t('pool.form.save')"
      >
        {{ t('pool.form.save') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.stack { overflow-wrap:anywhere; }
.list { list-style:none; margin:0; padding:0; }
.note { display:flex; flex-direction:column; align-items:flex-start; gap:var(--space-3);
  padding-block-start:var(--space-2); }
.action { min-inline-size:0; }
.btn.danger { margin-inline-end:auto; color:var(--error-fg); }
@media (max-width:639px) {
  .btn.action { padding-inline:var(--space-2); font-size:var(--text-meta); }
}
</style>
