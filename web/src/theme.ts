import { useSyncExternalStore } from 'react'

// 外观：跟随系统 / 浅色 / 深色。选择保存在本机，渲染前就写到 <html data-theme>，避免闪烁。
export type ThemeMode = 'system' | 'light' | 'dark'

const key = 'milo.theme'
const listeners = new Set<() => void>()
const media = () => window.matchMedia?.('(prefers-color-scheme: dark)')

function stored(): ThemeMode {
  try { const value = localStorage.getItem(key); return value === 'light' || value === 'dark' ? value : 'system' } catch { return 'system' }
}

let mode: ThemeMode = stored()

function resolve(value: ThemeMode) { return value === 'dark' || (value === 'system' && !!media()?.matches) ? 'dark' : 'light' }

export function applyTheme(animate = false) {
  const root = document.documentElement
  if (animate) {
    root.classList.add('milo-theme-switching')
    window.setTimeout(() => root.classList.remove('milo-theme-switching'), 260)
  }
  root.dataset.theme = resolve(mode)
}

function notify() { listeners.forEach(listener => listener()) }

export function setThemeMode(next: ThemeMode) {
  mode = next
  try { if (next === 'system') localStorage.removeItem(key); else localStorage.setItem(key, next) } catch { /* 存不下就只在本次会话生效 */ }
  applyTheme(true)
  notify()
}

// 跟随系统时，系统外观切换也同步过来。
media()?.addEventListener?.('change', () => { if (mode === 'system') { applyTheme(true); notify() } })

export function useTheme() {
  const current = useSyncExternalStore(listener => { listeners.add(listener); return () => { listeners.delete(listener) } }, () => mode)
  return { mode: current, resolved: resolve(current), setMode: setThemeMode }
}
