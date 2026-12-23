<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { CreatedAccessKey } from '@/entities/access-key'
import { Download } from '@/shared/icons'
import { UiBanner } from '@/shared/ui/banner'
import { UiButton } from '@/shared/ui/button'
import { UiCopyField } from '@/shared/ui/copy-field'
import { UiDialog } from '@/shared/ui/dialog'
import { downloadCredentials } from '../model/credentialsFile'

defineProps<{ created: CreatedAccessKey }>()
const emit = defineEmits<{ close: []; copied: [ok: boolean] }>()
const { t } = useI18n()
</script>

<template>
  <UiDialog
    :open="true"
    :title="t('keys.secret.title')"
    :close-label="t('keys.dialog.close')"
    @update:open="(open) => !open && emit('close')"
  >
    <div class="body">
      <UiBanner tone="warning">{{ t('keys.secret.warning') }}</UiBanner>
      <UiCopyField
        :caption="t('keys.card.id')"
        :value="created.access_key_id"
        @copied="(ok) => emit('copied', ok)"
      />
      <UiCopyField
        secret
        :caption="t('keys.secret.label')"
        :value="created.secret_access_key"
        :copy-label="t('keys.secret.copy')"
        :show-label="t('keys.secret.show')"
        :hide-label="t('keys.secret.hide')"
        :hidden-label="t('keys.secret.hidden')"
        @copied="(ok) => emit('copied', ok)"
      />
      <UiButton block @click="downloadCredentials(created)">
        <Download class="icon" aria-hidden="true" />
        {{ t('keys.secret.download') }}
      </UiButton>
      <UiButton block variant="primary" @click="emit('close')">{{ t('keys.secret.done') }}</UiButton>
    </div>
    <slot />
  </UiDialog>
</template>

<style scoped>
.body { display:flex; flex-direction:column; gap:var(--space-4); }
</style>
