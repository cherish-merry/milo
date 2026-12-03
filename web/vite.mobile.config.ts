import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'

// 手机网页（src/mobile）单独构建：产物在 dist-mobile，由 Milo Cloud 在 /m/ 下提供，不打进客户端。
// 开发时 /api 转到本机的调度服务（MILO_CLOUD_TARGET，默认 http://127.0.0.1:8800）。
export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, '.', '')
  const proxy = { '/api': { target: env.MILO_CLOUD_TARGET || 'http://127.0.0.1:8800', changeOrigin: false } }
  return {
    plugins: [react()],
    base: '/m/',
    // 手机浏览器按 iOS 15 的 Safari 兜底，和客户端一致；样式另外照顾旧的安卓内核（Chrome 80 起），
    // 否则打包会把它们还需要的带前缀写法（如 -webkit-background-clip）删掉，渐变文字变成一块色块。
    build: { target: 'safari15', cssTarget: ['safari15', 'chrome80'], outDir: 'dist-mobile', emptyOutDir: true, rollupOptions: { input: 'mobile.html' } },
    cacheDir: 'node_modules/.vite-mobile',
    server: { host: '127.0.0.1', port: 1430, strictPort: true, proxy, open: false },
    preview: { host: '127.0.0.1', proxy },
    clearScreen: false,
  }
})
