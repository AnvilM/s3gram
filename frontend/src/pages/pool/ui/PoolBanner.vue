<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { UiBanner } from '@/shared/ui/banner'
import { UiButton } from '@/shared/ui/button'
import type { Banner, BannerAction } from '../model/banner'

const props = defineProps<{ banner: Banner; checking: boolean }>()
const emit = defineEmits<{ act: [action: BannerAction] }>()
const { t } = useI18n()

const text = computed(() =>
  [
    t(`pool.banner.${props.banner.key}`, props.banner.params),
    ...props.banner.consequences.map((key) => t(`pool.banner.${key}`)),
  ].join(' '),
)

const actionLabel = computed(() => {
  const { kind, target } = props.banner.action
  if (kind === 'token') return t('pool.banner.replaceToken')
  if (kind === 'check') return t('pool.banner.check')
  return t(target === 'bot' ? 'pool.banner.openBot' : 'pool.banner.openChat')
})
</script>

<template>
  <UiBanner :tone="banner.tone">
    {{ text }}
    <template #action>
      <UiButton
        :loading="checking && banner.action.kind === 'check'"
        :loading-label="actionLabel"
        @click="emit('act', banner.action)"
      >
        {{ actionLabel }}
      </UiButton>
    </template>
  </UiBanner>
</template>
