import { useCallback, useEffect, useState } from 'react'
import { CircleAlert, ExternalLink, LoaderCircle, RefreshCw, Wallet } from 'lucide-react'
import { inDesktopShell, openExternalURL, request } from '../api'

// 设置 → 用量顶部：推理服务按余额收费时显示余额、充值和最近的流水。
// 充值时由本机后端带着令牌向调度服务下单，拿到 Waffo 收银台链接后用系统浏览器打开；付款成功后调度服务收到回调入账，
// 这里在等待付款期间定时刷新余额。服务没有开启计费时整块不显示。
type Entry = { id: number; kind: 'topup' | 'usage' | 'refund' | 'adjust'; micros: number; balance_after_micros: number; note?: string; created: string }
type Order = { id: string; amount: string; currency: string; status: 'pending' | 'paid' | 'refunded'; checkout_url?: string; created: string }
type Billing = { enabled: boolean; exempt?: boolean; currency: string; balance: string; balance_micros: number; topup: boolean; presets?: string[]; min_topup?: string; max_topup?: string; entries: Entry[]; orders: Order[] }
type BillingView = { configured: boolean; billing?: Billing }

const micros = (n: number) => n / 1_000_000
const POLL_MS = 5000, POLL_LIMIT_MS = 15 * 60 * 1000

function openURL(url: string) {
  if (inDesktopShell()) void openExternalURL(url).catch(() => window.open(url, '_blank', 'noopener'))
  else window.open(url, '_blank', 'noopener')
}

export function BillingPanel({ zh }: { zh: boolean }) {
  const [view, setView] = useState<BillingView>(), [error, setError] = useState('')
  const [amount, setAmount] = useState(''), [busy, setBusy] = useState(false)
  const [waiting, setWaiting] = useState<{ url: string; since: number; balance: number }>()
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
  // 等付款期间定时刷新，余额变了（回调到账）就停。
  useEffect(() => {
    if (!waiting) return
    const timer = window.setInterval(() => {
      void load().then(next => {
        const balance = next?.billing?.balance_micros
        if ((balance !== undefined && balance > waiting.balance) || Date.now() - waiting.since > POLL_LIMIT_MS) setWaiting(undefined)
      })
    }, POLL_MS)
    return () => window.clearInterval(timer)
  }, [waiting, load])

  const billing = view?.billing
  if (!view && !error) return null
  if (error && !billing) return <div className="usage-error" role="alert"><CircleAlert size={16} aria-hidden="true"/><span>{error}</span><button type="button" onClick={() => void load()}><RefreshCw size={14} aria-hidden="true"/>{zh ? '重试' : 'Retry'}</button></div>
  if (!view?.configured || !billing?.enabled) return null

  const money = (n: number) => new Intl.NumberFormat(zh ? 'zh-CN' : 'en-US', { style: 'currency', currency: billing.currency, minimumFractionDigits: 2, maximumFractionDigits: n !== 0 && Math.abs(n) < 1 ? 4 : 2 }).format(n)
  const f = { cost: money }
  const empty = !billing.exempt && billing.balance_micros <= 0
  const chosen = amount.trim()

  async function topup() {
    if (!chosen) return
    setBusy(true); setError('')
    try {
      const order = await request<{ checkout_url: string }>('/api/inference/billing/topup', { method: 'POST', body: JSON.stringify({ amount: chosen }) })
      openURL(order.checkout_url)
      setWaiting({ url: order.checkout_url, since: Date.now(), balance: billing!.balance_micros })
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const kindLabel = (kind: Entry['kind']) => ({ topup: zh ? '充值' : 'Top-up', usage: zh ? '推理' : 'Usage', refund: zh ? '退款扣回' : 'Refund', adjust: zh ? '调整' : 'Adjustment' })[kind] ?? kind
  const time = new Intl.DateTimeFormat(zh ? 'zh-CN' : 'en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })

  return <section className="usage-section billing-panel" aria-labelledby="billing-title">
    <div className="usage-section-heading"><h2 id="billing-title">{zh ? '余额与充值' : 'Balance and top-up'}</h2>
      <button type="button" className="billing-refresh" onClick={() => void load()} aria-label={zh ? '刷新余额' : 'Refresh balance'}><RefreshCw size={14} aria-hidden="true"/>{zh ? '刷新' : 'Refresh'}</button></div>
    <div className="billing-card">
      <div className="billing-balance">
        <Wallet size={18} aria-hidden="true"/>
        <div><span>{zh ? '账户余额' : 'Balance'}</span><b className={empty ? 'billing-negative' : undefined}>{f.cost(micros(billing.balance_micros))}</b>
          <small>{billing.exempt ? (zh ? '这个账号不计费' : 'This account is not charged') : empty ? (zh ? '余额不足，推理服务已暂停，充值后即可继续使用' : 'Out of credit. Top up to keep using the inference service') : (zh ? '每轮结束按模型单价扣费' : 'Charged per turn at model prices')}</small></div>
      </div>
      {billing.topup && !billing.exempt && <div className="billing-topup">
        <div className="billing-presets" role="radiogroup" aria-label={zh ? '充值金额' : 'Top-up amount'}>
          {(billing.presets || []).map(p => <button key={p} type="button" role="radio" aria-checked={chosen === p} onClick={() => setAmount(p)}>{f.cost(Number(p))}</button>)}
          <label className="billing-custom"><span className="usage-sr">{zh ? '自定义金额' : 'Custom amount'}</span><input inputMode="decimal" placeholder={zh ? `其他金额（${billing.min_topup}–${billing.max_topup}）` : `Other (${billing.min_topup}–${billing.max_topup})`} value={(billing.presets || []).includes(chosen) ? '' : amount} onChange={event => setAmount(event.target.value.replace(/[^0-9.]/g, ''))}/></label>
        </div>
        <button type="button" className="billing-pay" disabled={!chosen || busy} onClick={() => void topup()}>{busy ? <LoaderCircle size={14} className="usage-spin" aria-hidden="true"/> : null}{busy ? (zh ? '正在下单…' : 'Creating order…') : chosen ? (zh ? `充值 ${f.cost(Number(chosen) || 0)}` : `Top up ${f.cost(Number(chosen) || 0)}`) : (zh ? '选择金额' : 'Choose an amount')}</button>
      </div>}
      {billing.topup && !billing.exempt && <p className="billing-note">{zh ? '在浏览器的 Waffo 收银台付款，支持银行卡和电子钱包；税费按所在地另计，到账额度为所选金额。' : 'Pay in the Waffo checkout in your browser. Taxes are added by location; you receive the amount you chose as credit.'}</p>}
      {!billing.topup && !billing.exempt && <p className="billing-note">{zh ? '这个推理服务没有开通在线充值，请联系管理员加额度。' : 'Online top-up is not available on this service. Ask your administrator for credit.'}</p>}
      {waiting && <p className="billing-waiting" role="status"><LoaderCircle size={14} className="usage-spin" aria-hidden="true"/>{zh ? '已在浏览器打开收银台，付款完成后余额会自动更新。' : 'Checkout opened in your browser. Your balance updates once payment completes.'} <a href={waiting.url} onClick={event => { event.preventDefault(); openURL(waiting.url) }}>{zh ? '没有打开？再次打开' : 'Not opened? Open again'}<ExternalLink size={13} aria-hidden="true"/></a></p>}
      {error && <p className="billing-error" role="alert">{error}</p>}
    </div>
    {billing.entries.length > 0 && <div className="usage-table-wrap"><table className="usage-table billing-entries"><thead><tr><th scope="col">{zh ? '时间' : 'Time'}</th><th scope="col">{zh ? '类型' : 'Type'}</th><th scope="col">{zh ? '说明' : 'Detail'}</th><th scope="col">{zh ? '金额' : 'Amount'}</th><th scope="col">{zh ? '余额' : 'Balance'}</th></tr></thead>
      <tbody>{billing.entries.slice(0, 10).map(e => <tr key={e.id}><th scope="row">{time.format(new Date(e.created))}</th><td>{kindLabel(e.kind)}</td><td className="billing-detail">{e.note || ''}</td><td className={e.micros < 0 ? undefined : 'billing-positive'}>{e.micros > 0 ? '+' : ''}{f.cost(micros(e.micros))}</td><td>{f.cost(micros(e.balance_after_micros))}</td></tr>)}</tbody></table></div>}
  </section>
}
