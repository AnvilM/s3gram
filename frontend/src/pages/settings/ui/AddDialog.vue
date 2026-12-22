<script setup lang="ts">
import { computed, ref, useId, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { UiBadge } from '@/shared/ui/badge'
import { UiButton } from '@/shared/ui/button'
import { UiCheckbox } from '@/shared/ui/choice'
import { UiDialog } from '@/shared/ui/dialog'
import { FieldMessage } from '@/shared/ui/text-field'
import type { MemberView } from '../model/memberView'
import { type Role, ROLES } from '../model/roles'

const props = defineProps<{ role: Role | null; candidates: MemberView[]; pendingKey?: string }>()
const emit = defineEmits<{ close: []; submit: [ids: number[]] }>()
const { t } = useI18n()

const selected = ref<number[]>([])
const invalid = ref(false)
const choices = useTemplateRef('choices')
const errorId = useId()

const bots = computed(() => !!props.role && ROLES[props.role].kind === 'bot')
const saving = computed(() => props.pendingKey === 'add')

watch(
  () => props.role,
  () => {
    selected.value = []
    invalid.value = false
  },
)
watch(
  () => props.candidates,
  (candidates) => {
    selected.value = selected.value.filter((id) => candidates.some((c) => c.id === id))
  },
)

function toggle(id: number, checked: boolean) {
  selected.value = checked ? [...selected.value, id] : selected.value.filter((other) => other !== id)
  invalid.value = false
}

function submit() {
  if (selected.value.length) return emit('submit', selected.value)
  invalid.value = true
  choices.value?.querySelector('input')?.focus()
}
</script>

<template>
  <UiDialog
    :open="role !== null"
    :title="role ? t(`settings.role.${role}.dialog`) : ''"
    :close-label="t('settings.dialog.close')"
    :busy="saving"
    @update:open="(open) => !open && emit('close')"
  >
    <div v-if="role" class="body">
      <template v-if="candidates.length">
        <p>{{ t('settings.dialog.choose') }}</p>
        <div ref="choices">
          <UiCheckbox
            v-for="candidate in candidates"
            :key="candidate.id"
            :model-value="selected.includes(candidate.id)"
            :aria-invalid="invalid || undefined"
            :aria-describedby="invalid ? errorId : undefined"
            @update:model-value="(checked) => toggle(candidate.id, checked)"
          >
            <span class="label">
              <span class="name">{{ candidate.name }}</span>
              <UiBadge v-if="candidate.badge" :tone="candidate.badge.tone">{{ t(candidate.badge.key) }}</UiBadge>
            </span>
          </UiCheckbox>
        </div>
        <FieldMessage
          v-if="invalid"
          :id="errorId"
          :error="t(bots ? 'settings.dialog.pickBot' : 'settings.dialog.pickChat')"
        />
      </template>
      <p v-else>{{ t(bots ? 'settings.dialog.allBots' : 'settings.dialog.allChats') }}</p>
      <i18n-t
        :keypath="bots ? 'settings.dialog.newBots' : 'settings.dialog.newChats'"
        tag="p"
        class="t-meta"
        scope="global"
      >
        <template #pool>
          <RouterLink to="/pool">{{ t('settings.poolLink') }}</RouterLink>
        </template>
      </i18n-t>
      <div class="actions">
        <template v-if="candidates.length">
          <UiButton variant="ghost" @click="!saving && emit('close')">{{ t('settings.dialog.cancel') }}</UiButton>
          <UiButton
            variant="primary"
            :loading="saving"
            :loading-label="t('settings.dialog.submit')"
            @click="submit"
          >
            {{ t('settings.dialog.submit') }}
          </UiButton>
        </template>
        <UiButton v-else variant="primary" @click="emit('close')">{{ t('settings.dialog.ok') }}</UiButton>
      </div>
    </div>
    <slot />
  </UiDialog>
</template>

<style scoped>
.body { display:flex; flex-direction:column; gap:var(--space-5); }
.label { display:flex; flex-wrap:wrap; align-items:center; gap:var(--space-2); min-inline-size:0; }
.name { min-inline-size:0; overflow-wrap:anywhere; }
.actions { display:flex; flex-wrap:wrap; justify-content:flex-end; gap:var(--space-2); }
@media (max-width:639px) { .actions > * { flex:1; } }
</style>
