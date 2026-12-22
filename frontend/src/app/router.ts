import { createRouter, createWebHistory } from 'vue-router'
import { HomePage } from '@/pages/home'
import { LoginPage } from '@/pages/login'
import { token } from '@/shared/auth'

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', component: HomePage },
    { path: '/login', component: LoginPage },
    { path: '/:path(.*)*', redirect: '/' },
  ],
})

// Without a token only the sign-in page is open; with one it is skipped.
router.beforeEach((to) => {
  if (!token.value) return to.path === '/login' || '/login'
  return to.path !== '/login' || '/'
})
