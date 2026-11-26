import { useCallback, useEffect, useState } from 'react'
import { ChevronRight } from 'lucide-react'
import { request } from '../api'
import { MiloMark } from '../ui/BrandIcons'
import type { Billing } from './BillingPanel'
import { InferenceServiceDialog, type ServiceSettings } from './InferenceService'

// 侧栏底部的 Milo Cloud 小卡片：已连接时显示订阅状态（开了订阅时），点开设置 → 订阅与用量；
// 这个版本内置了 Milo Cloud 但还没连接时，是一张「连接 Milo Cloud」卡片，点开直接连接；没有内置时不显示。
export function SidebarCloud({ zh, openUsage }: { zh: boolean; openUsage: () => void }) {
  const [service, setService] = useState<ServiceSettings>(), [billing, setBilling] = useState<Billing>()
  const [connecting, setConnecting] = useState(false)
  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const value = await request<ServiceSettings>('/api/inference', { signal })
      if (signal?.aborted) return
      setService(value)
      if (!value?.connected) { setBilling(undefined); return }
      const view = await request<{ configured: boolean; billing?: Billing }>('/api/inference/billing', { signal }).catch(() => undefined)
      if (!signal?.aborted) setBilling(view?.billing?.enabled && !view.billing.exempt ? view.billing : undefined)
    } catch { if (!signal?.aborted) setService(undefined) }
  }, [])
  useEffect(() => { const abort = new AbortController(); void load(abort.signal); return () => abort.abort() }, [load])
  if (!service?.available) return null
  const connected = service.connected
  const until = billing?.expires ? new Intl.DateTimeFormat(zh ? 'zh-CN' : 'en-US', { month: 'short', day: 'numeric' }).format(new Date(billing.expires)) : ''
  const detail = !connected ? (zh ? '订阅即用，不装运行时' : 'Subscribe, nothing to install')
    : !billing ? (zh ? '已连接' : 'Connected')
    : billing.active ? (zh ? `订阅至 ${until}` : `Subscribed until ${until}`)
    : billing.expires ? (zh ? '订阅已到期' : 'Subscription ended') : (zh ? '未订阅' : 'Not subscribed')
  const cta = connected && billing && !billing.active ? (billing.expires ? (zh ? '续订' : 'Renew') : (zh ? '订阅' : 'Subscribe')) : ''
  return <>
    <button type="button" className={`sidebar-cloud${connected ? '' : ' is-cta'}`} onClick={() => connected ? openUsage() : setConnecting(true)} aria-label={connected ? `Milo Cloud · ${detail}` : (zh ? '连接 Milo Cloud' : 'Connect Milo Cloud')}>
      <MiloMark size={24} />
      <span className="sidebar-cloud-text"><b>{connected ? 'Milo Cloud' : (zh ? '连接 Milo Cloud' : 'Connect Milo Cloud')}</b><small>{detail}</small></span>
      {cta ? <span className="sidebar-cloud-action">{cta}</span> : <ChevronRight size={16} aria-hidden="true" />}
    </button>
    {connecting && <InferenceServiceDialog zh={zh} close={() => setConnecting(false)} saved={() => { setConnecting(false); void load() }} />}
  </>
}
