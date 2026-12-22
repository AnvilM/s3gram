import { createRouter, createWebHistory } from 'vue-router'
import { LoginPage } from '@/pages/login'

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', component: LoginPage },
    { path: '/:path(.*)*', redirect: '/login' },
  ],
})
