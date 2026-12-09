import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// base './' + runtime-инъекция <base href> из Go = один билд работает
// под любым префиксом (/schedule, /apps/rasp, /) без пересборки.
export default defineConfig({
  base: './',
  plugins: [react()],
  build: { outDir: 'dist', sourcemap: false, chunkSizeWarningLimit: 900 },
  server: {
    port: 5173,
    proxy: {
      '/api':  { target: process.env.DEV_API || 'http://localhost:8080', changeOrigin: true },
      '/feed': { target: process.env.DEV_API || 'http://localhost:8080', changeOrigin: true },
    },
  },
})