<script setup lang="ts">
import { onClickOutside, onKeyStroke } from '@vueuse/core'
import { h, ref, useId, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { type Locale, useLocale } from '@/shared/i18n'
import { Check, ChevronDown, ChevronUp, Languages } from '@/shared/icons'
import NavItem from './NavItem.vue'

/** A language code in place of an icon, so that the options differ in the collapsed Sidebar. */
const code = (text: string) => () => h('span', { class: 'code' }, text)

// A language is named in itself, so that its speakers find it from any other one.
const OPTIONS = [
  { value: 'ru', icon: code('RU'), name: 'Русский' },
  { value: 'en', icon: code('EN'), name: 'English' },
] as const

defineProps<{ collapsed: boolean }>()
const { t, locale } = useI18n()
const { set } = useLocale()

const open = ref(false)
const listId = useId()
const root = useTemplateRef('root')
const button = useTemplateRef('button')

/** Closes the list and hands the focus to its button, as the focused option goes away with the list. */
function closeToButton() {
  open.value = false
  ;(button.value?.$el as HTMLElement | undefined)?.focus()
}

function choose(value: Locale) {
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
  <div ref="root" class="language" :class="{ 'is-collapsed': collapsed }">
    <NavItem
      ref="button"
      class="main-button"
      :icon="Languages"
      :label="t('language.change')"
      :collapsed="collapsed"
      :aria-label="collapsed ? t('language.change') : undefined"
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
            :label="option.name"
            :lang="option.value"
            :collapsed="collapsed"
            :aria-label="collapsed ? option.name : undefined"
            :aria-pressed="locale === option.value"
            @click="choose(option.value)"
          >
            <Check v-if="locale === option.value" class="icon check" aria-hidden="true" />
          </NavItem>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.language { display:flex; flex-direction:column; }
.main-button { flex:none; }
.drawer { display:grid; grid-template-rows:0fr; transition:grid-template-rows var(--dur-base) var(--ease-out); }
.drawer.is-open { grid-template-rows:1fr; }
.clip { min-block-size:0; overflow:hidden; }
.options { display:flex; flex-direction:column; gap:var(--space-1); padding-block-start:var(--space-1); }
/* The list clips what leaves it, so the focus ring is drawn inside. */
.option:focus-visible { outline-offset:-3px; }
.option :deep(.code) { display:inline-grid; place-items:center; flex:none; font-size:var(--text-meta); }
.chevron, .check { margin-inline-start:auto; }
.language.is-collapsed .check { display:none; }
</style>
