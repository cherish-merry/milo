import { useCallback, useEffect, useState } from 'react'
import { BadgeCheck, CircleAlert, ExternalLink, LoaderCircle, RefreshCw } from 'lucide-react'
import { request } from '../api'
import { openInBrowser as openURL } from '../externalLink'

// 设置 → 订阅与用量顶部：Milo Cloud 按订阅收费（不按 token 扣费），这里显示订阅状态、到期时间、套餐和订阅记录。
// 订阅时由本机后端带着令牌向调度服务按套餐下单，拿到 Waffo 收银台链接后用系统浏览器打开；付款成功后调度服务收到回调延长订阅，
// 这里在等待付款期间定时刷新，到期时间变了就停。服务没有开启订阅时整块不显示。
type Entry = { id: number; kind: 'purchase' | 'refund' | 'grant'; days: number; expires_after: string; note?: string; created: string }
type Order = { id: string; plan: string; plan_name: string; days: number; amount: string; currency: string; status: 'pending' | 'paid' | 'refunded'; checkout_url?: string; created: string }
export type Plan = { id: string; name: string; price: string; days: number; once?: boolean }
// 额度：5 小时窗口和每周窗口已用的百分比（不含金额），reset 是窗口清零的时间，窗口还没开始时为空。
type QuotaWindow = { limited: boolean; percent: number; reset?: string }
export type Quota = { limited: boolean; five_hour: QuotaWindow; weekly: QuotaWindow; total?: QuotaWindow }
export type Billing = { enabled: boolean; exempt?: boolean; active: boolean; plan?: string; expires?: string; currency: string; checkout: boolean; plans: Plan[]; entries: Entry[]; orders: Order[]; quota?: Quota; renewal?: 'active' | 'canceling' | 'past_due'; manage_url?: string }
type BillingView = { configured: boolean; billing?: Billing }

const POLL_MS = 5000, POLL_LIMIT_MS = 15 * 60 * 1000

export function BillingPanel({ zh }: { zh: boolean }) {
  const [view, setView] = useState<BillingView>(), [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [waiting, setWaiting] = useState<{ url: string; since: number; expires: string }>()
  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const next = await request<BillingView>('/api/inference/billing', { signal })
      if (!signal?.aborted) { setView(next); setError('') }
      return next
    } catch (e) {
      if (!signal?.aborted) setError((e as Error).message)
    }
  }, [])
  useEffect(() => {
    const abort = new AbortController()
    void load(abort.signal)
    return () => abort.abort()
  }, [load])
  // 等付款期间定时刷新，到期时间变了（回调生效）就停。
  useEffect(() => {
    if (!waiting) return
    const timer = window.setInterval(() => {
      void load().then(next => {
        const expires = next?.billing?.expires || ''
        if (expires !== waiting.expires || Date.now() - waiting.since > POLL_LIMIT_MS) setWaiting(undefined)
      })
    }, POLL_MS)
    return () => window.clearInterval(timer)
  }, [waiting, load])

  const billing = view?.billing
  if (!view && !error) return null
  if (error && !billing) return <div className="usage-error" role="alert"><CircleAlert size={16} aria-hidden="true"/><span>{error}</span><button type="button" onClick={() => void load()}><RefreshCw size={14} aria-hidden="true"/>{zh ? '重试' : 'Retry'}</button></div>
  const quota = billing?.quota
  // 没开订阅但有额度时（例如内部密钥）只显示额度。
  if (!view?.configured || !billing || (!billing.enabled && !quota?.limited)) return null

  const money = (value: string) => {
    try { return new Intl.NumberFormat(zh ? 'zh-CN' : 'en-US', { style: 'currency', currency: billing.currency || 'USD', minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(Number(value) || 0) }
    catch { return `${value} ${billing.currency}` }
  }
  const date = new Intl.DateTimeFormat(zh ? 'zh-CN' : 'en-US', { year: 'numeric', month: 'long', day: 'numeric' })
  const time = new Intl.DateTimeFormat(zh ? 'zh-CN' : 'en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
  const plans = billing.plans || []
  const current = plans.find(p => p.id === billing.plan)
  const expired = !billing.active && !!billing.expires
  const status = billing.exempt ? (zh ? '免订阅' : 'No subscription needed') : billing.active ? (zh ? '已订阅' : 'Subscribed') : expired ? (zh ? '已到期' : 'Expired') : (zh ? '未订阅' : 'Not subscribed')
  const detail = billing.exempt ? (zh ? '这个账号不需要订阅就能用 Milo Cloud' : 'This account can use Milo Cloud without a subscription')
    : billing.active && billing.renewal === 'active' ? (zh ? `${current ? `${current.name} · ` : ''}${date.format(new Date(billing.expires!))} 自动续费` : `${current ? `${current.name} · ` : ''}renews ${date.format(new Date(billing.expires!))}`)
    : billing.active && billing.renewal === 'canceling' ? (zh ? `已取消自动续费，用到 ${date.format(new Date(billing.expires!))}` : `Auto-renewal canceled; available until ${date.format(new Date(billing.expires!))}`)
    : billing.renewal === 'past_due' ? (zh ? '续费扣款没有成功，请在「管理订阅」里更新付款方式' : 'The renewal payment failed. Update your payment method in Manage subscription')
    : billing.active ? (zh ? `${current ? `${current.name} · ` : ''}${date.format(new Date(billing.expires!))} 到期` : `${current ? `${current.name} · ` : ''}ends ${date.format(new Date(billing.expires!))}`)
    : expired ? (zh ? `已于 ${date.format(new Date(billing.expires!))} 到期，续订后即可继续使用` : `Ended ${date.format(new Date(billing.expires!))}. Renew to keep using Milo Cloud`)
    : (zh ? '订阅后即可使用 Milo Cloud 的模型，订阅期内不按 token 计费' : 'Subscribe to use Milo Cloud models, with no per-token charges')

  async function subscribe(plan: Plan) {
    if (busy) return
    setBusy(plan.id); setError('')
    try {
      const order = await request<{ checkout_url: string }>('/api/inference/billing/subscribe', { method: 'POST', body: JSON.stringify({ plan: plan.id }) })
      openURL(order.checkout_url)
      setWaiting({ url: order.checkout_url, since: Date.now(), expires: billing!.expires || '' })
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy('')
    }
  }

  const kindLabel = (kind: Entry['kind']) => ({ purchase: zh ? '订阅' : 'Purchase', refund: zh ? '退款' : 'Refund', grant: zh ? '开通' : 'Granted' })[kind] ?? kind
  const days = (n: number) => zh ? `${n > 0 ? '+' : ''}${n} 天` : `${n > 0 ? '+' : ''}${n} days`
  // 自动续费中（含扣款失败、Waffo 还在重试）：不再显示订阅按钮，避免多出一份每月扣款
  const renewing = billing.renewal === 'active' || billing.renewal === 'past_due'
  // 每个套餐一张卡片：自动续费的叫「订阅」，单次的叫「购买 N 天」，不随当前状态改名，免得用户猜意思
  const option = (p: Plan) => {
    const label = p.once ? (zh ? `购买 ${p.days} 天` : `Buy ${p.days} days`) : (zh ? '订阅' : 'Subscribe')
    const note = p.once
      ? (zh ? `付一次用 ${p.days} 天，不会自动扣款；到期前再买，天数接着往后加。支持支付宝、微信支付和银行卡。` : `Pay once for ${p.days} days with no automatic charges; buy again before it ends to add more days. Alipay, WeChat Pay and cards accepted.`)
      : (zh ? '每期开始时自动扣款，可随时在「管理订阅」里取消，取消后用到本期结束。支持银行卡、Apple Pay 和 Google Pay。' : 'Charged automatically each period; cancel anytime in Manage subscription and keep access until the period ends. Cards, Apple Pay and Google Pay accepted.')
    const loading = busy === p.id
    return <div key={p.id} className="billing-option">
      <div className="billing-option-head"><b>{p.name}</b><span className="billing-option-tag">{p.once ? (zh ? '不自动续费' : 'No auto-renewal') : (zh ? '按月自动续费' : 'Renews monthly')}</span></div>
      <p className="billing-option-price"><b>{money(p.price)}</b><span> / {zh ? `${p.days} 天` : `${p.days} days`}</span></p>
      <p className="billing-note">{note}</p>
      <button type="button" className="billing-pay" disabled={!!busy} aria-busy={loading} onClick={() => void subscribe(p)}>{loading ? <LoaderCircle size={14} className="usage-spin" aria-hidden="true"/> : null}{loading ? (zh ? '正在下单…' : 'Creating order…') : `${label} ${money(p.price)}`}</button>
    </div>
  }

  const quotaRow = (label: string, w: QuotaWindow, note?: string) => {
    const percent = Math.max(0, Math.min(100, w.percent))
    const reset = note || (!w.limited ? (zh ? '不限' : 'Unlimited') : w.reset ? (zh ? `${time.format(new Date(w.reset))} 重置` : `Resets ${time.format(new Date(w.reset))}`) : (zh ? '下一次使用时开始计时' : 'Starts with your next request'))
    return <div className={`quota-row${w.limited && percent >= 100 ? ' quota-full' : ''}`}>
      <div className="quota-label"><span>{label}</span><b>{w.limited ? (zh ? `已用 ${percent}%` : `${percent}% used`) : '—'}</b></div>
      {w.limited && <div className="quota-bar" role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent}><i style={{ transform: `scaleX(${percent / 100})` }}/></div>}
      <small>{reset}</small>
    </div>
  }
  const quotaCard = quota?.limited && <div className="billing-card quota-card">
    {quotaRow(zh ? '5 小时额度' : '5-hour limit', quota.five_hour)}
    {quotaRow(zh ? '每周额度' : 'Weekly limit', quota.weekly)}
    {quota.total?.limited && quotaRow(zh ? '总额度' : 'Total limit', quota.total, zh ? '用完后不再恢复' : 'Does not reset')}
    <p className="billing-note">{zh ? '额度从窗口里的第一次使用开始计时，到点自动恢复；用完后要等重置才能开始新的对话。' : 'Each window starts with your first request and resets automatically. When a limit is reached, new conversations wait until it resets.'}</p>
  </div>

  if (!billing.enabled) return <section className="usage-section billing-panel" aria-labelledby="billing-title">
    <div className="usage-section-heading"><h2 id="billing-title">{zh ? '额度' : 'Usage limits'}</h2>
      <button type="button" className="billing-refresh" onClick={() => void load()} aria-label={zh ? '刷新额度' : 'Refresh limits'}><RefreshCw size={14} aria-hidden="true"/>{zh ? '刷新' : 'Refresh'}</button></div>
    {quotaCard}
  </section>

  return <section className="usage-section billing-panel" aria-labelledby="billing-title">
    <div className="usage-section-heading"><h2 id="billing-title">{zh ? '订阅' : 'Subscription'}</h2>
      <button type="button" className="billing-refresh" onClick={() => void load()} aria-label={zh ? '刷新订阅状态' : 'Refresh subscription'}><RefreshCw size={14} aria-hidden="true"/>{zh ? '刷新' : 'Refresh'}</button></div>
    <div className="billing-card">
      <div className="billing-balance">
        <BadgeCheck size={18} aria-hidden="true"/>
        <div><span>{zh ? 'Milo Cloud 订阅' : 'Milo Cloud subscription'}</span><b className={expired ? 'billing-negative' : undefined}>{status}</b>
          <small>{detail}</small></div>
      </div>
      {billing.manage_url && !billing.exempt && <div className="billing-topup">
        <span className="billing-note">{zh ? '取消或恢复续费、更换付款方式、下载发票，都在 Waffo 顾客中心里操作，用付款时的邮箱登录。' : 'Cancel or resume renewal, change your payment method and download invoices in the Waffo customer portal. Sign in with the email you paid with.'}</span>
        <button type="button" className="billing-manage" onClick={() => openURL(billing.manage_url!)}>{zh ? '管理订阅' : 'Manage subscription'}<ExternalLink size={13} aria-hidden="true"/></button>
      </div>}
      {billing.checkout && !billing.exempt && !renewing && plans.length > 0 && <div className="billing-options">{plans.map(option)}</div>}
      {billing.checkout && !billing.exempt && !renewing && <p className="billing-note">{zh ? '在浏览器的 Waffo 收银台付款，税费按所在地另计。' : 'You pay in the Waffo checkout in your browser; taxes are added by location.'}</p>}
      {!billing.checkout && !billing.exempt && !billing.active && <p className="billing-note">{zh ? 'Milo Cloud 暂未开放在线订阅，请稍后再试。' : 'Online subscription is not open yet. Please check back later.'}</p>}
      {waiting && <p className="billing-waiting" role="status"><LoaderCircle size={14} className="usage-spin" aria-hidden="true"/>{zh ? '已在浏览器打开收银台，付款完成后订阅状态会自动更新。' : 'Checkout opened in your browser. Your subscription updates once payment completes.'} <a href={waiting.url} onClick={event => { event.preventDefault(); openURL(waiting.url) }}>{zh ? '没有打开？再次打开' : 'Not opened? Open again'}<ExternalLink size={13} aria-hidden="true"/></a></p>}
      {error && <p className="billing-error" role="alert">{error}</p>}
    </div>
    {quotaCard}
    {billing.entries.length > 0 && <div className="usage-table-wrap"><table className="usage-table billing-entries"><thead><tr><th scope="col">{zh ? '时间' : 'Time'}</th><th scope="col">{zh ? '类型' : 'Type'}</th><th scope="col">{zh ? '说明' : 'Detail'}</th><th scope="col">{zh ? '天数' : 'Days'}</th><th scope="col">{zh ? '到期' : 'Ends'}</th></tr></thead>
      <tbody>{billing.entries.slice(0, 10).map(e => <tr key={e.id}><th scope="row">{time.format(new Date(e.created))}</th><td>{kindLabel(e.kind)}</td><td className="billing-detail">{e.note || ''}</td><td className={e.days < 0 ? undefined : 'billing-positive'}>{days(e.days)}</td><td>{date.format(new Date(e.expires_after))}</td></tr>)}</tbody></table></div>}
  </section>
}
