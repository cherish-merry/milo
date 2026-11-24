import { useEffect, useState, type KeyboardEvent } from 'react'
import { CircleAlert, LoaderCircle, RefreshCw } from 'lucide-react'
import { request } from '../api'
import { BillingPanel } from './BillingPanel'
import './usage-stats.css'

// 设置 → 用量：登录用户在 Milo 推理服务上的用量。用量由调度服务记账（推理服务器每轮计量），
// 本机后端带着令牌代为读取；本机运行时（Claude Code、Codex）的用量不在这里统计。
export type UsageTotals = { turns: number; requests: number; input_tokens: number; output_tokens: number; cache_read_input_tokens: number; cache_creation_input_tokens: number; cost: number }
export type UsageReport = { from: string; to: string; timezone: string; currency: string; priced: boolean; unpriced_models?: string[]; total: UsageTotals; days: (UsageTotals & { date: string })[]; models: (UsageTotals & { model: string; kind?: string })[] }
type UsageView = { configured: boolean; account?: string; usage?: UsageReport & { user?: string } }

const ranges = [7, 30, 90]
export const tokens = (t: UsageTotals) => t.input_tokens + t.output_tokens + t.cache_read_input_tokens + t.cache_creation_input_tokens

export function usageFormat(zh: boolean, currency = 'USD') {
  const locale = zh ? 'zh-CN' : 'en-US'
  const full = new Intl.NumberFormat(locale), compact = new Intl.NumberFormat(locale, { notation: 'compact', maximumFractionDigits: 1 })
  const day = new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric', timeZone: 'UTC' })
  return {
    number: (n: number) => full.format(n),
    compact: (n: number) => n < 10000 ? full.format(n) : compact.format(n),
    cost: (n: number) => new Intl.NumberFormat(locale, { style: 'currency', currency, minimumFractionDigits: 2, maximumFractionDigits: n > 0 && n < 1 ? 4 : 2 }).format(n),
    day: (date: string) => day.format(new Date(`${date}T00:00:00Z`)),
  }
}

export function UsageSettings({ zh, connect }: { zh: boolean; connect: () => void }) {
  const [days, setDays] = useState(30), [revision, setRevision] = useState(0)
  const [state, setState] = useState<{ key: string; view?: UsageView; error?: string }>({ key: '' })
  const key = `${days}:${revision}`
  useEffect(() => {
    const abort = new AbortController()
    request<UsageView>(`/api/inference/usage?days=${days}`, { signal: abort.signal })
      .then(view => { if (!abort.signal.aborted) setState({ key, view }) })
      .catch(e => { if (!abort.signal.aborted) setState({ key, error: (e as Error).message }) })
    return () => abort.abort()
  }, [days, key])
  // 换范围时保留上一份数据直到新数据到达，图表不闪成加载态。
  const loading = state.key !== key, view = state.view, report = view?.usage
  return <div className="usage-stats" aria-busy={loading}>
    <div className="usage-toolbar">
      <span>{view?.configured && view.account ? (zh ? `账号 ${view.account}` : `Account ${view.account}`) : ''}</span>
      <div className="theme-switch" role="radiogroup" aria-label={zh ? '统计范围' : 'Range'}>{ranges.map(n => <button key={n} type="button" role="radio" aria-checked={days === n} onClick={() => setDays(n)}>{zh ? `${n} 天` : `${n} days`}</button>)}</div>
    </div>
    {state.error && !loading ? <div className="usage-error" role="alert"><CircleAlert size={16} aria-hidden="true"/><span>{state.error}</span><button type="button" onClick={() => setRevision(n => n + 1)}><RefreshCw size={14} aria-hidden="true"/>{zh ? '重试' : 'Retry'}</button></div>
      : !view ? <div className="usage-loading"><LoaderCircle size={16} className="usage-spin" aria-hidden="true"/>{zh ? '正在读取用量…' : 'Loading usage…'}</div>
      : !view.configured || !report ? <div className="usage-empty"><strong>{zh ? '还没有连接 Milo 推理服务' : 'Not connected to the Milo inference service'}</strong><p>{zh ? '这里统计你在推理服务上的用量。连接后，用推理服务的模型对话就会计入。' : 'This page shows your usage of the inference service. Once connected, conversations with its models are counted here.'}</p><button type="button" onClick={connect}>{zh ? '去连接' : 'Connect'}</button></div>
      : <><BillingPanel zh={zh}/><UsageBody zh={zh} report={report}/></>}
  </div>
}

function UsageBody({ zh, report }: { zh: boolean; report: UsageReport }) {
  const f = usageFormat(zh, report.currency), total = report.total, active = report.days.filter(day => day.turns > 0 || tokens(day) > 0).length
  return <>
    <div className="usage-tiles">
      <div className="usage-tile"><span>Token</span><b>{f.compact(tokens(total))}</b><small>{zh ? `输入 ${f.compact(total.input_tokens)} · 输出 ${f.compact(total.output_tokens)} · 缓存 ${f.compact(total.cache_read_input_tokens + total.cache_creation_input_tokens)}` : `Input ${f.compact(total.input_tokens)} · Output ${f.compact(total.output_tokens)} · Cache ${f.compact(total.cache_read_input_tokens + total.cache_creation_input_tokens)}`}</small></div>
      <div className="usage-tile"><span>{zh ? '轮次' : 'Turns'}</span><b>{f.number(total.turns)}</b><small>{zh ? `调用模型 ${f.number(total.requests)} 次` : `${f.number(total.requests)} model calls`}</small></div>
      {report.priced ? <div className="usage-tile"><span>{zh ? '估算金额' : 'Estimated cost'}</span><b>{f.cost(total.cost)}</b><small>{report.unpriced_models?.length ? (zh ? '部分模型没有单价，未计入' : 'Some models have no price') : (zh ? '按管理员配置的单价' : 'At the admin’s configured prices')}</small></div>
        : <div className="usage-tile"><span>{zh ? '活跃天数' : 'Active days'}</span><b>{f.number(active)}</b><small>{zh ? `共 ${report.days.length} 天` : `of ${report.days.length} days`}</small></div>}
    </div>
    <DailyUsage zh={zh} report={report}/>
    <section className="usage-section"><h2>{zh ? '按模型' : 'By model'}</h2>{report.models.length ? <ModelTable zh={zh} report={report}/> : <p className="usage-none">{zh ? '这段时间没有使用推理服务。' : 'No inference service usage in this period.'}</p>}</section>
    <p className="usage-footnote">{zh ? `按 ${report.timezone} 时区按天统计，由推理服务器在每轮结束时计量（包括子 Agent 和权限判断等后台调用）。本机运行时（Claude Code、Codex）的用量不在这里统计。` : `Counted per day in ${report.timezone}, metered by the inference servers at the end of each turn (including subagents and background calls such as permission checks). Usage of local runtimes (Claude Code, Codex) is not included.`}
      {report.priced && (zh ? '金额按管理员配置的单价估算，仅供参考。' : ' Costs are estimates at the admin’s configured prices.')}
      {!!report.unpriced_models?.length && (zh ? `没有单价、未计入金额的模型：${report.unpriced_models.join('、')}。` : ` Models without a price (not in the cost): ${report.unpriced_models.join(', ')}.`)}</p>
  </>
}

// niceCeil 把刻度上限取到 1、2、5 × 10ⁿ。
function niceCeil(value: number) {
  if (value <= 0) return 1
  const power = 10 ** Math.floor(Math.log10(value)), fraction = value / power
  return (fraction <= 1 ? 1 : fraction <= 2 ? 2 : fraction <= 5 ? 5 : 10) * power
}

// 每日 Token：单一序列的柱状图，悬停或用方向键查看某一天；也可以切到表格看确切数值。
function DailyUsage({ zh, report }: { zh: boolean; report: UsageReport }) {
  const [view, setView] = useState<'chart' | 'table'>('chart'), [active, setActive] = useState<number>()
  const f = usageFormat(zh, report.currency), days = report.days, top = niceCeil(Math.max(0, ...days.map(tokens)))
  const peak = days.reduce<(typeof days)[number] | undefined>((best, day) => !best || tokens(day) > tokens(best) ? day : best, undefined)
  const shown = active === undefined ? undefined : days[active]
  function step(event: KeyboardEvent) {
    const last = days.length - 1, current = active ?? last
    const next = event.key === 'ArrowLeft' ? Math.max(0, current - 1) : event.key === 'ArrowRight' ? Math.min(last, current + 1) : event.key === 'Home' ? 0 : event.key === 'End' ? last : undefined
    if (next !== undefined) { event.preventDefault(); setActive(next) } else if (event.key === 'Escape') setActive(undefined)
  }
  // 提示框放在柱子旁边、不挡住柱子：右半边的放到左侧，左半边的放到右侧。
  const side = active !== undefined && active >= days.length / 2 ? 'left' : 'right'
  return <section className="usage-section">
    <div className="usage-section-heading"><h2>{zh ? '每日 Token' : 'Tokens per day'}</h2>
      <div className="theme-switch" role="radiogroup" aria-label={zh ? '显示方式' : 'View'}><button type="button" role="radio" aria-checked={view === 'chart'} onClick={() => setView('chart')}>{zh ? '图表' : 'Chart'}</button><button type="button" role="radio" aria-checked={view === 'table'} onClick={() => setView('table')}>{zh ? '表格' : 'Table'}</button></div></div>
    {view === 'table' ? <DayTable zh={zh} report={report}/> : <div className="usage-chart">
      <div className="usage-chart-scale" aria-hidden="true"><span>{f.compact(top)}</span><span>{f.compact(top / 2)}</span><span>0</span></div>
      <div className="usage-chart-plot" tabIndex={0} role="group" onKeyDown={step} onMouseLeave={() => setActive(undefined)} onBlur={() => setActive(undefined)}
        aria-label={zh ? `每日 Token，${f.day(report.from)} 至 ${f.day(report.to)}${peak && tokens(peak) ? `，最高 ${f.day(peak.date)} ${f.number(tokens(peak))}` : '，没有用量'}。用方向键逐天查看。` : `Tokens per day, ${f.day(report.from)} to ${f.day(report.to)}${peak && tokens(peak) ? `, peak ${f.day(peak.date)} at ${f.number(tokens(peak))}` : ', no usage'}. Use arrow keys to step through days.`}>
        <div className={active === undefined ? 'usage-chart-bars' : 'usage-chart-bars has-active'} style={{ gridTemplateColumns: `repeat(${days.length}, minmax(0, 1fr))` }} aria-hidden="true">
          {days.map((day, i) => <div key={day.date} className={i === active ? 'usage-bar active' : 'usage-bar'} onMouseEnter={() => setActive(i)}><span style={{ height: tokens(day) > 0 ? `max(2px, ${tokens(day) / top * 100}%)` : 0 }}/></div>)}
        </div>
        <span className="usage-sr" aria-live="polite">{shown ? `${f.day(shown.date)}：${f.number(tokens(shown))} Token，${zh ? `${shown.turns} 轮` : `${shown.turns} turns`}` : ''}</span>
        {shown && <div className={`usage-tooltip ${side}`} style={{ left: `${(active! + 0.5) / days.length * 100}%` }} aria-hidden="true">
          <b>{f.day(shown.date)}</b><span>{f.number(tokens(shown))} Token · {zh ? `${shown.turns} 轮` : `${shown.turns} turns`}</span>
          {tokens(shown) > 0 && <small>{zh ? `输入 ${f.number(shown.input_tokens)} · 输出 ${f.number(shown.output_tokens)}` : `Input ${f.number(shown.input_tokens)} · Output ${f.number(shown.output_tokens)}`}</small>}
          {tokens(shown) > 0 && <small>{zh ? `缓存读取 ${f.number(shown.cache_read_input_tokens)} · 缓存写入 ${f.number(shown.cache_creation_input_tokens)}` : `Cache read ${f.number(shown.cache_read_input_tokens)} · Cache write ${f.number(shown.cache_creation_input_tokens)}`}</small>}
          {report.priced && shown.cost > 0 && <small>{zh ? '估算 ' : 'Est. '}{f.cost(shown.cost)}</small>}
        </div>}
      </div>
      <div className="usage-chart-axis" aria-hidden="true"><span>{f.day(report.from)}</span><span>{f.day(report.to)}</span></div>
    </div>}
  </section>
}

function DayTable({ zh, report }: { zh: boolean; report: UsageReport }) {
  const f = usageFormat(zh, report.currency), rows = report.days.filter(day => day.turns > 0 || tokens(day) > 0).reverse()
  if (!rows.length) return <p className="usage-none">{zh ? '这段时间没有使用推理服务。' : 'No inference service usage in this period.'}</p>
  return <div className="usage-table-wrap"><table className="usage-table"><thead><tr><th scope="col">{zh ? '日期' : 'Date'}</th><th scope="col">{zh ? '轮次' : 'Turns'}</th><th scope="col">Token</th><th scope="col">{zh ? '输入' : 'Input'}</th><th scope="col">{zh ? '输出' : 'Output'}</th>{report.priced && <th scope="col">{zh ? '估算金额' : 'Est. cost'}</th>}</tr></thead>
    <tbody>{rows.map(day => <tr key={day.date}><th scope="row">{f.day(day.date)}</th><td>{f.number(day.turns)}</td><td>{f.number(tokens(day))}</td><td>{f.number(day.input_tokens)}</td><td>{f.number(day.output_tokens)}</td>{report.priced && <td>{f.cost(day.cost)}</td>}</tr>)}</tbody></table></div>
}

function ModelTable({ zh, report }: { zh: boolean; report: UsageReport }) {
  const f = usageFormat(zh, report.currency), unpriced = new Set(report.unpriced_models || [])
  return <div className="usage-table-wrap"><table className="usage-table"><thead><tr><th scope="col">{zh ? '模型' : 'Model'}</th><th scope="col">{zh ? '轮次' : 'Turns'}</th><th scope="col">{zh ? '调用' : 'Calls'}</th><th scope="col">{zh ? '输入' : 'Input'}</th><th scope="col">{zh ? '输出' : 'Output'}</th><th scope="col">{zh ? '缓存读取' : 'Cache read'}</th><th scope="col">{zh ? '缓存写入' : 'Cache write'}</th>{report.priced && <th scope="col">{zh ? '估算金额' : 'Est. cost'}</th>}</tr></thead>
    <tbody>{report.models.map(row => <tr key={`${row.model}/${row.kind || ''}`}><th scope="row">{row.model}{row.kind === 'skill-review' && <small title={zh ? '上传技能时推理服务用这个模型做风险审核，用掉的 token 算在你名下' : 'Tokens this model used to review the skills you uploaded'}>{zh ? ' · 技能审核' : ' · skill review'}</small>}</th><td>{f.number(row.turns)}</td><td>{f.number(row.requests)}</td><td>{f.number(row.input_tokens)}</td><td>{f.number(row.output_tokens)}</td><td>{f.number(row.cache_read_input_tokens)}</td><td>{f.number(row.cache_creation_input_tokens)}</td>{report.priced && <td>{unpriced.has(row.model) ? (zh ? '无单价' : 'No price') : f.cost(row.cost)}</td>}</tr>)}</tbody></table></div>
}
