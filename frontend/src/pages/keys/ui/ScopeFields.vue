<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { KeyMode } from '@/entities/access-key'
import { Plus, RefreshCw } from '@/shared/icons'
import { UiButton } from '@/shared/ui/button'
import { UiCheckbox } from '@/shared/ui/choice'
import { UiSegmented } from '@/shared/ui/segmented'
import { FieldMessage, TextField } from '@/shared/ui/text-field'
import { isBucketName } from '../model/bucketName'
import type { BucketCatalog, FieldProblem, KeyDraft } from '../model/draft'

const props = defineProps<{
  catalog: BucketCatalog
  /** The buckets of the stored key. */
  stored?: string[]
  error?: FieldProblem
}>()
const mode = defineModel<KeyMode>('mode', { required: true })
const scope = defineModel<KeyDraft['scope']>('scope', { required: true })
const buckets = defineModel<string[]>('buckets', { required: true })
const { t } = useI18n()

const modes = computed<{ value: KeyMode; label: string }[]>(() => [
  { value: 'read-write', label: t('keys.mode.readWrite') },
  { value: 'read-only', label: t('keys.mode.readOnly') },
])
const scopes = computed<{ value: KeyDraft['scope']; label: string }[]>(() => [
  { value: 'all', label: t('keys.form.scopeAll') },
  { value: 'selected', label: t('keys.form.scopeSelected') },
])

const added = ref<string[]>([])
const names = computed(() =>
  [...new Set([...(props.catalog.names ?? []), ...(props.stored ?? []), ...added.value, ...buckets.value])].sort(),
)

function toggle(name: string, checked: boolean) {
  const rest = buckets.value.filter((other) => other !== name)
  buckets.value = checked ? [...rest, name] : rest
}

const adding = shallowRef(false)
const newName = ref('')
const newError = shallowRef(false)
const nameInput = useTemplateRef('nameInput')
const root = useTemplateRef('root')

watch(newName, (value) => {
  if (newError.value) newError.value = !isBucketName(value.trim())
})

/** The first control of the bucket list, or the button that adds one. */
function focus() {
  root.value?.querySelector<HTMLElement>('input:not([type="radio"]), .new-bucket')?.focus()
}
defineExpose({ focus })

async function startAdding() {
  adding.value = true
  await nextTick()
  nameInput.value?.focus()
}

async function add() {
  const name = newName.value.trim()
  newError.value = !isBucketName(name)
  if (newError.value) return nameInput.value?.focus()
  if (!added.value.includes(name)) added.value = [...added.value, name]
  toggle(name, true)
  newName.value = ''
  adding.value = false
  await nextTick()
  root.value?.querySelector<HTMLElement>('.new-bucket')?.focus()
}
</script>

<template>
  <div class="group">
    <p class="t-label">{{ t('keys.form.access') }}</p>
    <UiSegmented v-model="mode" :options="modes" :label="t('keys.form.access')" />
  </div>
  <div ref="root" class="group">
    <p class="t-label">{{ t('keys.form.buckets') }}</p>
    <UiSegmented v-model="scope" :options="scopes" :label="t('keys.form.buckets')" />
    <p v-if="scope === 'all'" class="t-meta">{{ t('keys.form.scopeAllHint') }}</p>
    <template v-else>
      <div v-if="catalog.failed" class="failed">
        <FieldMessage :error="t('keys.form.bucketsFailed')" />
        <UiButton size="sm" @click="catalog.retry">
          <RefreshCw class="icon" aria-hidden="true" />
          {{ t('keys.error.retry') }}
        </UiButton>
      </div>
      <div>
        <UiCheckbox
          v-for="name in names"
          :key="name"
          class="bucket"
          :model-value="buckets.includes(name)"
          @update:model-value="(checked) => toggle(name, checked)"
        >
          {{ name }}
        </UiCheckbox>
      </div>
      <div v-if="adding" class="adder">
        <TextField
          ref="nameInput"
          v-model="newName"
          :label="t('keys.form.bucketName')"
          :error="newError ? t('keys.form.bucketInvalid') : undefined"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          @keydown.enter.prevent="add"
        />
        <UiButton size="sm" @click="add">{{ t('keys.form.addBucket') }}</UiButton>
      </div>
      <UiButton v-else class="new-bucket" variant="ghost" size="sm" block @click="startAdding">
        <Plus class="icon" aria-hidden="true" />
        {{ t('keys.form.newBucket') }}
      </UiButton>
      <FieldMessage v-if="error" role="alert" :error="t(`keys.form.${error}`)" />
    </template>
  </div>
</template>

<style scoped>
.group { display:flex; flex-direction:column; gap:var(--space-2); }
.failed,.adder { display:flex; flex-direction:column; align-items:flex-start; gap:var(--space-2); }
.adder > .field { align-self:stretch; }
.bucket { overflow-wrap:anywhere; }
</style>
