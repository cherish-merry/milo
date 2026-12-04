import { useId } from 'react'
import { balanceLow, formatBalance, useRateProvider, quotaLevel, relevantWindows, tightestOf, resetCountdown, tightestWindow, useMinuteClock, useRuntimeQuota, windowName, type RateBalance, type RateProvider, type RateWindow } from './rateLimits'
import './runtime-quota.css'

// 订阅额度跟着模型走（方案三）：输入框模型按钮旁一条额度条，模型面板的运行时列每个图标下一条余量，选中的运行时在模型列表下列出各个窗口。
// 上下文窗口已经用圆环表示，这里一律用横条，免得两个圆圈混在一起。

function Bar({ percent, className = '' }: { percent: number; className?: string }) {
  const level = quotaLevel(percent)
  return <span className={`rq-bar is-${level} ${className}`} aria-hidden="true"><i style={{ transform: `scaleX(${Math.max(0, Math.min(100, percent)) / 100})` }} /></span>
}

function windowLine(w: RateWindow, now: number, zh: boolean) {
  return w.resets_at ? resetCountdown(w.resets_at, now, zh, true) : (zh ? '下一次使用时开始计时' : 'Starts with your next request')
}

// 额度快用完的那句话：说是哪个窗口、多久后恢复，并指向「换一个运行时」。
function warningText(p: RateProvider, w: RateWindow, now: number, zh: boolean) {
  const name = windowName(w, zh)
  const reset = w.resets_at ? resetCountdown(w.resets_at, now, zh, true) : ''
  if (w.used_percent >= 100) return zh ? `${p.name} ${name}额度用完了${reset ? `，${reset}` : ''}。可以先换一个运行时。` : `${p.name} ${name} limit reached${reset ? `. ${reset}` : ''}. Switch to another runtime for now.`
  return zh ? `${p.name} ${name}额度快用完了${reset ? `，${reset}` : ''}。` : `${p.name} ${name} limit is almost used up${reset ? `. ${reset}` : ''}.`
}

// 按量付费的运行时（DeepSeek）：没有额度条，只写余额；余额不足时同样标出来并可点开换一个。
function BalanceMeter({ provider, balance, zh, open }: { provider: RateProvider; balance: RateBalance; zh: boolean; open: () => void }) {
  const id = useId(), low = balanceLow(balance), money = formatBalance(balance, zh)
  return <button type="button" className={`quota-meter is-balance${low ? ' is-urgent' : ''}`} onClick={open} aria-label={zh ? `${provider.name} 余额 ${money}` : `${provider.name} balance ${money}`} aria-describedby={id}>
    <span className="quota-meter-tail">{zh ? '余额' : 'Balance'}</span>
    <span className="quota-meter-value">{money}</span>
    {low && <span className="quota-meter-alert">{balance.available ? (zh ? '余额不多了' : 'Running low') : (zh ? '余额不足' : 'Insufficient')}</span>}
    <span id={id} className="quota-popover" role="tooltip">
      <b>{provider.name}{provider.plan ? <small> · {provider.plan}</small> : null}</b>
      <BalanceLines balance={balance} zh={zh} />
      {low && <em>{balance.available ? (zh ? '余额不多了，记得去 DeepSeek 开放平台充值。' : 'Balance is running low. Top up on the DeepSeek platform.') : (zh ? '余额不足，DeepSeek 暂时用不了。可以先换一个运行时。点这里换一个。' : 'Insufficient balance. Switch to another runtime for now.')}</em>}
    </span>
  </button>
}

function BalanceLines({ balance, zh, label = true }: { balance: RateBalance; zh: boolean; label?: boolean }) {
  const part = (n: number) => formatBalance({ ...balance, total: n }, zh)
  return <span className="quota-balance-lines">
    <span className="quota-popover-top">{label ? <span>{zh ? '余额' : 'Balance'}</span> : <span />}<strong>{formatBalance(balance, zh)}</strong></span>
    <small>{zh ? `充值 ${part(balance.topped_up)} · 赠送 ${part(balance.granted)}` : `Topped up ${part(balance.topped_up)} · Granted ${part(balance.granted)}`}</small>
  </span>
}

// 输入框模型按钮左边的额度条：显示最紧的那个额度，悬停看全部窗口，点一下打开模型面板（快用完时就是去换一个）。
export function QuotaMeter({ runtime, model, zh, open }: { runtime: string; model?: string; zh: boolean; open: () => void }) {
  const provider = useRuntimeQuota(runtime), now = useMinuteClock(), id = useId()
  if (!provider) return null
  if (!provider.windows?.length) return provider.balance ? <BalanceMeter provider={provider} balance={provider.balance} zh={zh} open={open} /> : null
  const top = tightestOf(relevantWindows(provider, model)) || tightestWindow(provider)!
  const percent = Math.round(top.used_percent), level = quotaLevel(top.used_percent)
  const tail = top.kind === 'model' ? windowName(top, zh, true) : resetCountdown(top.resets_at, now, zh)
  const label = `${provider.name}${zh ? ' 额度' : ' usage'}：${provider.windows!.map(w => `${windowName(w, zh)} ${zh ? '已用' : ''}${Math.round(w.used_percent)}%${zh ? '' : ' used'}`).join('，')}`
  return <button type="button" className={`quota-meter is-${level}`} onClick={open} aria-label={label} aria-describedby={id}>
    <Bar percent={top.used_percent} />
    <span className="quota-meter-value">{percent}%</span>
    {tail && <span className="quota-meter-tail">{tail}</span>}
    {level !== 'normal' && <span className="quota-meter-alert">{level === 'full' ? (zh ? '已用完' : 'Used up') : (zh ? '快用完了' : 'Almost out')}</span>}
    <span id={id} className="quota-popover" role="tooltip">
      <b>{provider.name}{provider.plan ? <small> · {provider.plan}</small> : null}</b>
      {provider.windows!.map((w, i) => <span key={i} className="quota-popover-line">
        <span className="quota-popover-top"><span>{windowName(w, zh)}</span><strong>{zh ? `已用 ${Math.round(w.used_percent)}%` : `${Math.round(w.used_percent)}% used`}</strong></span>
        <Bar percent={w.used_percent} />
        <small>{windowLine(w, now, zh)}</small>
      </span>)}
      {level !== 'normal' && <em>{warningText(provider, top, now, zh)}{zh ? '点这里换一个。' : ' Click to switch.'}</em>}
    </span>
  </button>
}

// 模型面板运行时列：图标下方一条细条，表示最紧的额度。
export function RailQuota({ runtime, model }: { runtime: string; model?: string }) {
  const provider = useRuntimeQuota(runtime)
  if (!provider?.windows?.length) return null
  return <Bar percent={(tightestOf(relevantWindows(provider, model)) || tightestWindow(provider)!).used_percent} className="quota-rail" />
}

// 模型面板里，当前查看的运行时的额度详情。
export function QuotaDetail({ runtime, model, zh, setupKey }: { runtime: string; model?: string; zh: boolean; setupKey?: () => void }) {
  const provider = useRuntimeQuota(runtime), raw = useRateProvider(runtime), now = useMinuteClock()
  // DeepSeek 按量付费：dsh 和 Milo 里都没有 API key 时，在余额位置给一个填写入口。
  if (!provider && raw?.id === 'deepseek' && raw.status === 'unavailable' && setupKey) return <section className="quota-detail" aria-label={zh ? 'DeepSeek 余额' : 'DeepSeek balance'}>
    <header><b>{zh ? '余额' : 'Balance'}</b><small>{zh ? '按量付费' : 'Pay as you go'}</small></header>
    <div className="quota-balance-empty"><span>{zh ? '填上 API key 就能在这里看到余额' : 'Add an API key to see your balance here'}</span><button type="button" className="quota-balance-setup" onClick={setupKey}>{zh ? '填写 API key' : 'Add API key'}</button></div>
  </section>
  if (!provider) return null
  if (!provider.windows?.length) {
    const balance = provider.balance!, low = balanceLow(balance)
    return <section className="quota-detail" aria-label={zh ? `${provider.name} 余额` : `${provider.name} balance`}>
      <header><b>{zh ? '余额' : 'Balance'}</b>{provider.plan && <small>{provider.plan}</small>}</header>
      <BalanceLines balance={balance} zh={zh} label={false} />
      {low && <p className="quota-detail-alert" role="status">{balance.available ? (zh ? '余额不多了，记得充值。' : 'Balance is running low.') : (zh ? '余额不足，DeepSeek 暂时用不了。' : 'Insufficient balance.')}</p>}
    </section>
  }
  const top = tightestOf(relevantWindows(provider, model)) || tightestWindow(provider)!
  return <section className="quota-detail" aria-label={zh ? `${provider.name} 额度` : `${provider.name} usage`}>
    <header><b>{zh ? '额度' : 'Usage'}</b>{provider.plan && <small>{provider.plan}</small>}</header>
    <div className="quota-detail-rows">{provider.windows!.map((w, i) => <div key={i} className="quota-detail-row">
      <span className="quota-detail-top"><span className="quota-detail-name">{windowName(w, zh)}</span><b className={`is-${quotaLevel(w.used_percent)}`}>{Math.round(w.used_percent)}%</b><small>{w.resets_at ? resetCountdown(w.resets_at, now, zh) : ''}</small></span>
      <Bar percent={w.used_percent} />
    </div>)}</div>
    {quotaLevel(top.used_percent) !== 'normal' && <p className="quota-detail-alert" role="status" title={warningText(provider, top, now, zh)}>{warningText(provider, top, now, zh)}</p>}
  </section>
}
