import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// In development, Vite serves the frontend and passes API and WebSocket
// requests on to the Go server.
const backend = process.env.BACKEND_URL ?? 'http://localhost:8080'

export default defineConfig({
  plugins: [vue()],
  server: {
    proxy: {
      '/api': backend,
      '/ws': { target: backend, ws: true },
    },
  },
})
