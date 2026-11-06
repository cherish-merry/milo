import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, '.', '')
  // 保留浏览器访问的 Host，后端才能严格校验同源 Origin；不采用转发头建立信任。
  const proxy = { '/api': { target: env.MILO_API_TARGET || 'http://127.0.0.1:8766', changeOrigin: false } }
  return {
  plugins: [react()],
  server: { host: '127.0.0.1', port: 1420, strictPort: true, proxy },
  preview: { host: '127.0.0.1', proxy },
  clearScreen: false,
  }
})
