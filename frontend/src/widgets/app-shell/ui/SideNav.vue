<script setup lang="ts">
import { useQueryClient } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { token } from '@/shared/auth'
import { KeyRound, Layers, LayoutDashboard, LogOut, PanelLeft, Send, Settings } from '@/shared/icons'
import { AppBrand } from '@/shared/ui/brand'
import { UiButton } from '@/shared/ui/button'
import { useSidebarFold } from '../model/useSidebarFold'
import LanguageSwitcher from './LanguageSwitcher.vue'
import NavItem from './NavItem.vue'
import ThemeSwitcher from './ThemeSwitcher.vue'

// The bottom bar shows the first four.
const SECTIONS = [
  { to: '/', key: 'overview', icon: LayoutDashboard },
  { to: '/settings', key: 'settings', icon: Settings },
  { to: '/keys', key: 'keys', icon: KeyRound },
  { to: '/pool', key: 'pool', icon: Send },
  { to: '/storage', key: 'storage', icon: Layers },
]

const { t } = useI18n()
const router = useRouter()
const queryClient = useQueryClient()
const collapsed = useSidebarFold()

function signOut() {
  token.value = ''
  queryClient.clear()
  router.replace('/login')
}
</script>

<template>
  <aside class="side" :class="{ 'is-collapsed': collapsed }">
    <div class="top">
      <AppBrand class="side-brand" />
      <UiButton
        variant="ghost"
        size="sm"
        icon-only
        :aria-expanded="!collapsed"
        :aria-label="t(collapsed ? 'nav.expand' : 'nav.collapse')"
        @click="collapsed = !collapsed"
      >
        <PanelLeft class="icon icon-md" aria-hidden="true" />
      </UiButton>
    </div>
    <nav class="menu" :aria-label="t('nav.menu')">
      <NavItem
        v-for="section in SECTIONS"
        :key="section.to"
        :to="section.to"
        :icon="section.icon"
        :label="t(`nav.${section.key}`)"
        :collapsed="collapsed"
      />
    </nav>
    <div class="foot">
      <ThemeSwitcher :collapsed="collapsed" />
      <LanguageSwitcher :collapsed="collapsed" />
      <NavItem :icon="LogOut" :label="t('nav.signOut')" :collapsed="collapsed" @click="signOut" />
    </div>
  </aside>
</template>

<style scoped>
.side { position:sticky; inset-block-start:0; block-size:100vh; block-size:100dvh; display:flex;
  flex-direction:column; gap:var(--space-5); padding:var(--space-4); background:var(--bg-surface);
  border-inline-end:1px solid var(--border-subtle); overflow:hidden auto; }
.top { display:flex; align-items:center; justify-content:space-between; gap:var(--space-2); }
.menu, .foot { display:flex; flex-direction:column; gap:var(--space-1); }
.foot { margin-block-start:auto; }
@media (min-width:640px) {
  .side.is-collapsed .top { justify-content:center; }
  .side.is-collapsed .side-brand { display:none; }
}
@media (max-width:639px) {
  .side { position:fixed; z-index:var(--z-header); inset:auto 0 0; block-size:auto;
    padding:var(--space-2) var(--space-2) calc(var(--space-2) + env(safe-area-inset-bottom));
    border:0; border-block-start:1px solid var(--border-subtle); }
  .top, .foot { display:none; }
  .menu { flex-direction:row; }
  .menu > :nth-child(n + 5) { display:none; }
}
</style>
