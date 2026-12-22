import { fileURLToPath } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [vue()],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: {
    host: true,
    port: 3000,
    // The API is proxied, so the browser stays on one origin and needs no CORS.
    proxy: { '/ctl': process.env.FRONTEND_API_UPSTREAM || 'http://localhost:8080' },
  },
})
