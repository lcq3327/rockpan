import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  base: '/',
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    rollupOptions: {
      output: {
        manualChunks(id) {
          const normalized = id.replace(/\\/g, '/')
          if (normalized.includes('/node_modules/lucide-vue-next/')) {
            return 'vendor-icons'
          }
          if (normalized.includes('/node_modules/vue/') || normalized.includes('/node_modules/@vue/')) {
            return 'vendor-vue'
          }
          if (
            normalized.includes('/node_modules/artplayer/') ||
            normalized.includes('/node_modules/hls.js/') ||
            normalized.includes('/node_modules/mpegts.js/')
          ) {
            return 'vendor-player'
          }
          return undefined
        }
      }
    }
  }
})
