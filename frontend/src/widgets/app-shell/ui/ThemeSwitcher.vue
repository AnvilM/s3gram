<script setup lang="ts">
import { onClickOutside, onKeyStroke } from '@vueuse/core'
import { ref, useId, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, ChevronDown, ChevronUp, Monitor, Moon, Sun, SunMoon } from '@/shared/icons'
import { type ThemePreference, useTheme } from '@/shared/theme'
import NavItem from './NavItem.vue'

const OPTIONS = [
  { value: 'light', key: 'light', icon: Sun },
  { value: 'dark', key: 'dark', icon: Moon },
  { value: 'auto', key: 'device', icon: Monitor },
] as const

defineProps<{ collapsed: boolean }>()
const { t } = useI18n()
const { preference, set } = useTheme()

const open = ref(false)
const listId = useId()
const root = useTemplateRef('root')
const button = useTemplateRef('button')

/** Closes the list and hands the focus to its button, as the focused option goes away with the list. */
function closeToButton() {
  open.value = false
  ;(button.value?.$el as HTMLElement | undefined)?.focus()
}

function choose(value: ThemePreference) {
  set(value)
  closeToButton()
}

onClickOutside(root, () => {
  open.value = false
})
onKeyStroke('Escape', () => {
  if (open.value) closeToButton()
})
</script>

<template>
  <div ref="root" class="theme" :class="{ 'is-collapsed': collapsed }">
    <NavItem
      ref="button"
      class="main-button"
      :icon="SunMoon"
      :label="t('theme.change')"
      :collapsed="collapsed"
      :aria-label="collapsed ? t('theme.change') : undefined"
      :aria-expanded="open"
      :aria-controls="listId"
      @click="open = !open"
    >
      <component
        :is="open ? ChevronUp : ChevronDown"
        v-if="!collapsed"
        class="icon icon-md chevron"
        aria-hidden="true"
      />
    </NavItem>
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
.theme { display:flex; flex-direction:column; }
.main-button { flex:none; }
.drawer { display:grid; grid-template-rows:0fr; transition:grid-template-rows var(--dur-base) var(--ease-out); }
.drawer.is-open { grid-template-rows:1fr; }
.clip { min-block-size:0; overflow:hidden; }
.options { display:flex; flex-direction:column; gap:var(--space-1); padding-block-start:var(--space-1); }
/* The list clips what leaves it, so the focus ring is drawn inside. */
.option:focus-visible { outline-offset:-3px; }
.chevron, .check { margin-inline-start:auto; }
.theme.is-collapsed .check { display:none; }
</style>
