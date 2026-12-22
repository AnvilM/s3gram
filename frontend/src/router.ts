import { createRouter, createWebHistory } from 'vue-router'
import { token } from './shared/api/client'

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', component: () => import('./pages/LoginPage.vue') },
    { path: '/', component: () => import('./pages/PoolPage.vue') },
    { path: '/namespaces', component: () => import('./pages/NamespacesPage.vue') },
    { path: '/:path(.*)*', redirect: '/' },
  ],
})
router.beforeEach((to) => (to.path !== '/login' && !token.value ? '/login' : true))
