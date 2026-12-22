import '@fontsource-variable/geist'
import '@fontsource-variable/geist-mono'
import './styles/tokens.css'
import './styles/base.css'
import './styles/components.css'
import './styles/app.css'
import { VueQueryPlugin } from '@tanstack/vue-query'
import { createApp } from 'vue'
import App from './App.vue'
import { i18n } from './shared/i18n'
import { router } from './router'

createApp(App).use(router).use(i18n).use(VueQueryPlugin, {
  queryClientConfig: { defaultOptions: { queries: { retry: false } } },
}).mount('#app')
