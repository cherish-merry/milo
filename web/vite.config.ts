import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, '.', '')
  // 保留浏览器访问的 Host，后端才能严格校验同源 Origin；不采用转发头建立信任。
  const proxy = { '/api': { target: env.MILO_API_TARGET || 'http://127.0.0.1:8766', changeOrigin: false } }
  return {
  plugins: [react()],
  // 桌面壳声明支持 macOS 12（desktop/src-tauri/tauri.conf.json），窗口用的是系统自带的 WebKit，最老到 Safari 15：
  // 语法按它降级（后行断言等不支持的正则改成运行时构造，不再让整个脚本解析失败），缺的 API 由 src/polyfills.ts 补。
  // Windows 的 WebView2 常青，不受影响。
  build: { target: 'safari15', cssTarget: 'safari15' },
  // 端到端用例会在同一目录再起一个开发服务器：给它单独的依赖缓存目录，免得改写正在跑的那个的缓存
  // （缓存被改写会让正在用的页面整页重载、模块版本对不上）。
  ...(env.PLAYWRIGHT_PORT ? { cacheDir: 'node_modules/.vite-e2e' } : {}),
  server: { host: '127.0.0.1', port: 1420, strictPort: true, proxy },
  preview: { host: '127.0.0.1', proxy },
  clearScreen: false,
  }
})
