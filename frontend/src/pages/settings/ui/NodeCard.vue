<script setup lang="ts">
import { useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Plus, X } from '@/shared/icons'
import { UiButton } from '@/shared/ui/button'
import { UiCard } from '@/shared/ui/card'
import type { MemberView } from '../model/memberView'
import type { Role } from '../model/roles'
import MemberRow from './MemberRow.vue'

const props = defineProps<{ role: Role; rows: MemberView[]; pendingKey?: string }>()
const emit = defineEmits<{ remove: [id: number]; add: [] }>()
const { t } = useI18n()

const key = (id: number) => `remove:${props.role}:${id}`

const addButton = useTemplateRef('addButton')
let removing: number | undefined

function remove(id: number) {
  if (props.pendingKey === undefined) removing = id
  emit('remove', id)
}

// The focus of a removed row goes to the add button. A failed removal is forgotten.
watch(
  [() => props.rows, () => props.pendingKey],
  () => {
    if (removing === undefined) return
    if (!props.rows.some(({ id }) => id === removing)) {
      removing = undefined
      addButton.value?.$el.focus()
    } else if (props.pendingKey === undefined) {
      removing = undefined
    }
  },
  { flush: 'post' },
)
</script>

<template>
  <UiCard class="node">
    <h3>{{ t(`settings.role.${role}.title`) }}</h3>
    <p class="t-meta">{{ t(`settings.role.${role}.hint`) }}</p>
    <ul v-if="rows.length" class="list">
      <MemberRow v-for="member in rows" :key="member.id" :member="member">
        <UiButton
          variant="ghost"
          size="sm"
          icon-only
          :aria-label="t('settings.node.remove', { name: member.name })"
          :title="t('settings.node.remove', { name: member.name })"
          :loading="pendingKey === key(member.id)"
          :loading-label="t('settings.node.remove', { name: member.name })"
          @click="remove(member.id)"
        >
          <X class="icon icon-md" aria-hidden="true" />
        </UiButton>
      </MemberRow>
    </ul>
    <p v-else class="t-meta">{{ t('settings.node.empty') }}</p>
    <UiButton ref="addButton" class="add" size="sm" block @click="emit('add')">
      <Plus class="icon" aria-hidden="true" />
      {{ t(`settings.role.${role}.add`) }}
    </UiButton>
  </UiCard>
</template>

<style scoped>
.node { display:flex; flex-direction:column; gap:var(--space-3); }
.list { list-style:none; margin:0; padding:0; }
.add { margin-block-start:auto; }
</style>
