<script setup lang="ts">
import { onClickOutside, onKeyStroke } from '@vueuse/core'
import { ref, useId, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, ChevronDown, ChevronUp, Monitor, Moon, Sun, SunMoon } from '@/shared/icons'
import { type ThemePreference, useTheme } from '@/shared/theme'
import { UiButton } from '@/shared/ui/button'
import NavItem from './NavItem.vue'

const OPTIONS = [
  { value: 'light', key: 'light', icon: Sun },
  { value: 'dark', key: 'dark', icon: Moon },
  { value: 'auto', key: 'device', icon: Monitor },
] as const

defineProps<{ collapsed: boolean }>()
const { t } = useI18n()
const { preference, set, toggle } = useTheme()

const open = ref(false)
const listId = useId()
const root = useTemplateRef('root')
const arrow = useTemplateRef('arrow')

/** Closes the list and hands the focus to the arrow, as the focused option goes away with the list. */
function closeToArrow() {
  open.value = false
  ;(arrow.value?.$el as HTMLElement | undefined)?.focus()
}

function choose(value: ThemePreference) {
  set(value)
  closeToArrow()
}

onClickOutside(root, () => {
  open.value = false
})
onKeyStroke('Escape', () => {
  if (open.value) closeToArrow()
})
</script>

<template>
  <div ref="root" class="theme" :class="{ 'is-collapsed': collapsed }">
    <div class="controls">
      <NavItem
        class="main-button"
        :icon="SunMoon"
        :label="t('theme.change')"
        :collapsed="collapsed"
        @click="toggle"
      />
      <UiButton
        ref="arrow"
        class="arrow"
        variant="ghost"
        size="sm"
        icon-only
        :aria-expanded="open"
        :aria-controls="listId"
        :aria-label="t('theme.options')"
        @click="open = !open"
      >
        <component :is="open ? ChevronUp : ChevronDown" class="icon icon-md" aria-hidden="true" />
      </UiButton>
    </div>
    <div :id="listId" class="drawer" :class="{ 'is-open': open }" :inert="!open">
      <div class="clip">
        <div class="options">
          <NavItem
            v-for="option in OPTIONS"
            :key="option.value"
            class="option"
            :icon="option.icon"
            :label="t(`theme.${option.key}`)"
            :collapsed="collapsed"
            :aria-label="collapsed ? t(`theme.${option.key}`) : undefined"
            :aria-pressed="preference === option.value"
            @click="choose(option.value)"
          >
            <Check v-if="preference === option.value" class="icon check" aria-hidden="true" />
          </NavItem>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.controls { display:flex; align-items:center; gap:var(--space-1); }
.main-button { flex:1; }
.drawer { display:grid; grid-template-rows:0fr; transition:grid-template-rows var(--dur-base) var(--ease-out); }
.drawer.is-open { grid-template-rows:1fr; }
.clip { min-block-size:0; overflow:hidden; }
.options { display:flex; flex-direction:column; gap:var(--space-1); padding-block-start:var(--space-1); }
/* The list clips what leaves it, so the focus ring is drawn inside. */
.option:focus-visible { outline-offset:-3px; }
.check { margin-inline-start:auto; }
.theme.is-collapsed .controls { flex-direction:column; align-items:stretch; }
.theme.is-collapsed .arrow { inline-size:100%; }
.theme.is-collapsed .check { display:none; }
</style>
