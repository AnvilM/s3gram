<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { botName, chatName } from '@/entities/pool'
import { number } from '@/shared/lib/format'
import { UiButton } from '@/shared/ui/button'
import { UiCopyField } from '@/shared/ui/copy-field'
import { UiDialog } from '@/shared/ui/dialog'
import { useDeleteTasks } from '../api/queries'
import type { DeleteState, DeleteTask } from '../api/types'
import { stripError } from '../model/deletes'
import type { PoolData } from '../model/usePoolData'
import PartState from './PartState.vue'

const props = defineProps<{ data: PoolData; state: DeleteState }>()
const emit = defineEmits<{ close: []; copied: [ok: boolean] }>()
const { t } = useI18n()

const { data: pages, error, refetch, hasNextPage, isFetchingNextPage, fetchNextPage } =
  useDeleteTasks(props.state)
const part = { data: pages, error, refetch }
const tasks = computed(() => pages.value?.pages.flatMap((page) => page.items) ?? [])

const meta = (task: DeleteTask) =>
  t('pool.deletes.taskMeta', {
    chat: chatName(props.data.chats.find((chat) => chat.id === task.chat_id), task.chat_id),
    bot: botName(props.data.bots.find((bot) => bot.id === task.bot_id), task.bot_id),
    n: number(task.attempts),
  })
</script>

<template>
  <UiDialog
    :open="true"
    tall
    :title="t(`pool.deletes.tasks.${state}`)"
    :close-label="t('pool.entity.close')"
    @update:open="(open) => !open && emit('close')"
  >
    <PartState :parts="[part]">
      <ul v-if="tasks.length" class="tasks">
        <li v-for="task in tasks" :key="task.id">
          <p class="meta">{{ meta(task) }}</p>
          <p v-if="task.last_error" class="meta">{{ stripError(task.last_error) }}</p>
          <UiCopyField
            :caption="t('pool.copy.messageId')"
            :value="String(task.message_id)"
            @copied="(ok) => emit('copied', ok)"
          />
          <UiCopyField
            :caption="t('pool.copy.chatId')"
            :value="String(task.chat_id)"
            @copied="(ok) => emit('copied', ok)"
          />
        </li>
      </ul>
      <p v-else class="meta">{{ t('pool.deletes.none') }}</p>
    </PartState>
    <slot />
    <template v-if="hasNextPage" #actions>
      <UiButton :loading="isFetchingNextPage" @click="!isFetchingNextPage && fetchNextPage()">
        {{ t('pool.deletes.more') }}
      </UiButton>
    </template>
  </UiDialog>
</template>

<style scoped>
.tasks li { display:flex; flex-direction:column; gap:var(--space-2); padding-block:var(--space-3); border-block-end:1px solid var(--border-subtle);
  overflow-wrap:anywhere; font-variant-numeric:tabular-nums; }
.meta { color:var(--text-secondary); font-size:var(--text-meta); }
</style>
