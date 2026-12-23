import { createRouter, createWebHistory } from 'vue-router'
import { HomePage } from '@/pages/home'
import { KeysPage } from '@/pages/keys'
import { LoginPage } from '@/pages/login'
import { PoolPage } from '@/pages/pool'
import { SectionPage } from '@/pages/section'
import { SettingsPage } from '@/pages/settings'
import { token } from '@/shared/auth'

declare module 'vue-router' {
  interface RouteMeta {
    /** Message key of the page name, shown in the document title. */
    titleKey: string
  }
}

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', component: HomePage, meta: { titleKey: 'nav.overview' } },
    { path: '/settings', component: SettingsPage, meta: { titleKey: 'nav.settings' } },
    { path: '/keys', component: KeysPage, meta: { titleKey: 'nav.keys' } },
    { path: '/pool', component: PoolPage, meta: { titleKey: 'nav.pool' } },
    { path: '/storage', component: SectionPage, meta: { titleKey: 'nav.storage' } },
    { path: '/login', component: LoginPage, meta: { titleKey: 'login.title' } },
    { path: '/:path(.*)*', redirect: '/' },
  ],
})

// Without a token only the sign-in page is open; with one it is skipped.
router.beforeEach((to) => {
  if (!token.value) return to.path === '/login' || '/login'
  return to.path !== '/login' || '/'
})
