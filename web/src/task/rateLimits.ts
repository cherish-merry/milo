import { useEffect, useState, useSyncExternalStore } from 'react'
import { request } from '../api'

// 各运行时的订阅额度（照 Orca 的取法，见后端 /api/rate-limits）：全局只请求一份，输入框旁的额度条和模型面板共用。
// 五分钟自动刷新一次，窗口重新可见时也刷新；后端自己还有一分钟的缓存。
export type RateWindow = { kind: 'session' | 'weekly' | 'model' | 'monthly'; label?: string; used_percent: number; resets_at?: number; window_minutes?: number }
// 按量付费的运行时（DeepSeek）没有额度窗口，只有账户余额；available 为 false 表示余额不足。
export type RateBalance = { currency: string; total: number; granted: number; topped_up: number; available: boolean }
export type RateProvider = { id: string; name: string; plan?: string; status: 'ok' | 'unavailable' | 'error'; message?: string; windows?: RateWindow[]; balance?: RateBalance; updated_at: number }

export const QUOTA_URGENT = 90
const POLL_MS = 5 * 60 * 1000

let providers: RateProvider[] | undefined
let loading = false, subscribers = 0, timer = 0
const listeners = new Set<() => void>()
const emit = () => listeners.forEach(listener => listener())

export async function refreshRateLimits(force = false) {
  if (loading) return
  loading = true; emit()
  try {
    const next = await request<{ providers: RateProvider[] }>(`/api/rate-limits${force ? '?refresh=1' : ''}`)
    providers = next.providers || []
  } catch { /* 查不到就保留上一次的数字 */ }
  finally { loading = false; emit() }
}

const onVisible = () => { if (document.visibilityState === 'visible') void refreshRateLimits() }
function subscribe(listener: () => void) {
  listeners.add(listener)
  if (subscribers++ === 0) {
    if (!providers) void refreshRateLimits()
    timer = window.setInterval(() => void refreshRateLimits(), POLL_MS)
    document.addEventListener('visibilitychange', onVisible)
  }
  return () => {
    listeners.delete(listener)
    if (--subscribers === 0) { window.clearInterval(timer); document.removeEventListener('visibilitychange', onVisible) }
  }
}
let snapshot: { providers?: RateProvider[]; loading: boolean } = { loading: false }
function getSnapshot() {
  if (snapshot.providers !== providers || snapshot.loading !== loading) snapshot = { providers, loading }
  return snapshot
}

export function useRateLimits() { return useSyncExternalStore(subscribe, getSnapshot) }

// 某个运行时的额度或余额；没登录、没有限额也没有余额时返回 undefined。
export function useRuntimeQuota(runtime: string) {
  const { providers } = useRateLimits()
  const provider = providers?.find(p => p.id === runtime)
  return provider?.status === 'ok' && (provider.windows?.length || provider.balance) ? provider : undefined
}

// 某个运行时的原始查询结果（含没登录、没填 key 等状态），用来在面板里给出下一步入口。
export function useRateProvider(runtime: string) {
  const { providers } = useRateLimits()
  return providers?.find(p => p.id === runtime)
}

// 余额：人民币写 ¥23.40，其他币种按各自格式。
export function formatBalance(b: RateBalance, zh: boolean) {
  try { return new Intl.NumberFormat(zh ? 'zh-CN' : 'en-US', { style: 'currency', currency: b.currency || 'CNY', minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(b.total) }
  catch { return `${b.total.toFixed(2)} ${b.currency}` }
}
// 余额偏低的提醒线：人民币 5 元、其他币种 1 个单位以下，或接口说已不可用。
export const balanceLow = (b: RateBalance) => !b.available || b.total <= (b.currency === 'CNY' ? 5 : 1)

export const tightestWindow = (p: RateProvider) => (p.windows || []).reduce<RateWindow | undefined>((a, b) => !a || b.used_percent > a.used_percent ? b : a, undefined)
// 和当前模型相关的窗口：5 小时、每周、每月总是相关；某个模型单独的每周额度（如 Fable）只在正用这个模型时才算。
export function relevantWindows(p: RateProvider, model = '') {
  const name = model.toLowerCase()
  return (p.windows || []).filter(w => w.kind !== 'model' || (!!w.label && !!name && name.includes(w.label.toLowerCase())))
}
export const tightestOf = (windows: RateWindow[]) => windows.reduce<RateWindow | undefined>((a, b) => !a || b.used_percent > a.used_percent ? b : a, undefined)

export const quotaLevel = (percent: number) => percent >= 100 ? 'full' : percent >= QUOTA_URGENT ? 'urgent' : 'normal'

export function windowName(w: RateWindow, zh: boolean, short = false) {
  if (w.kind === 'model') return short ? (w.label || (zh ? '模型' : 'Model')) : `${w.label || (zh ? '模型' : 'Model')}${zh ? ' 本周' : ' weekly'}`
  if (w.kind === 'session') return short ? '5h' : (zh ? '5 小时' : '5 hours')
  if (w.kind === 'monthly') return short ? (zh ? '月' : 'Mo') : (zh ? '本月' : 'This month')
  return short ? (zh ? '周' : 'Wk') : (zh ? '本周' : 'This week')
}

// 倒计时：短格式「1h 27m / 2d 20h」，长格式「1小时 28分钟后重置」。
export function resetCountdown(resetsAt: number | undefined, now: number, zh: boolean, long = false) {
  if (!resetsAt) return ''
  const minutes = Math.max(0, Math.ceil((resetsAt - now) / 60000))
  const d = Math.floor(minutes / 1440), h = Math.floor(minutes % 1440 / 60), m = minutes % 60
  if (!long) return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : `${m}m`
  const parts = d ? [zh ? `${d}天` : `${d}d`, zh ? `${h}小时` : `${h}h`] : h ? [zh ? `${h}小时` : `${h}h`, zh ? `${m}分钟` : `${m}m`] : [zh ? `${m}分钟` : `${m}m`]
  return zh ? `${parts.join(' ')}后重置` : `Resets in ${parts.join(' ')}`
}

// 每到整分钟刷新一次倒计时。
export function useMinuteClock() {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    let timeout = 0
    const schedule = () => { timeout = window.setTimeout(() => { setNow(Date.now()); schedule() }, 60000 - Date.now() % 60000 + 50) }
    schedule()
    return () => window.clearTimeout(timeout)
  }, [])
  return now
}
