import { useEffect, useState, type ReactNode } from 'react'
import { ChevronDown } from 'lucide-react'
import './composer-tabs.css'

// 输入框顶边的标签页：每件等用户做的事一个标签，一次只展开一个；点当前标签折叠，点别的切换。
// 标签消失（事情做完）时自动切到剩下的第一个。
// 多于 max 个时只并排前几个，其余收成一个“还有 N 件等你”，点开是清单，点一行就展开那一件。
// title 是一句完整的字（提示、折叠清单用）；label 可选，是标签上分成两段画的样子：<em> 里是会省略的名字，<b> 里是保留的后缀。
export type ComposerTab = { id: string; title: string; label?: ReactNode; tone?: 'amber' | 'green' | 'neutral'; body: ReactNode; since?: string }

export const MAX_TABS = 3

// 等了多久，给人看：刚刚、N 分钟、N 小时、N 天。
export function ageText(since: string | undefined, zh: boolean, now = Date.now()) {
  const at = since ? Date.parse(since) : NaN
  if (!Number.isFinite(at)) return ''
  const minutes = Math.max(0, Math.round((now - at) / 60000))
  if (minutes < 1) return zh ? '刚刚' : 'just now'
  if (minutes < 60) return zh ? `${minutes} 分钟` : `${minutes} min`
  const hours = Math.round(minutes / 60)
  if (hours < 24) return zh ? `${hours} 小时` : `${hours} h`
  const days = Math.round(hours / 24)
  return zh ? `${days} 天` : `${days} d`
}

export function useComposerTabs(tabs: ComposerTab[], zh = true, max = MAX_TABS) {
  const [active, setActive] = useState<string>()
  const [collapsed, setCollapsed] = useState(false)
  const ids = tabs.map(tab => tab.id).join('|')
  useEffect(() => {
    if (!tabs.length) return
    if (!tabs.some(tab => tab.id === active)) { setActive(tabs[0].id); setCollapsed(false) }
  }, [ids]) // eslint-disable-line react-hooks/exhaustive-deps
  const current = tabs.find(tab => tab.id === active) || tabs[0]
  if (!current) return { strip: null, panel: null }
  // 并排的：前 max 个；当前展开的在后面时顶掉最后一个并排的。
  const moreID = '__more__'
  let shown = tabs.slice(0, max)
  if (tabs.length > max && !shown.some(tab => tab.id === current.id) && current.id !== moreID) shown = [...tabs.slice(0, max - 1), current]
  const folded = tabs.filter(tab => !shown.some(item => item.id === tab.id))
  const moreOpen = active === moreID && !collapsed
  const strip = <div className="composer-tabs" role="tablist">
    {shown.map(tab => {
      const selected = tab.id === current.id && active !== moreID
      return <button key={tab.id} type="button" role="tab" aria-selected={selected && !collapsed} aria-controls="composer-tab-panel" className={`composer-tab is-${tab.tone || 'neutral'}${selected ? ' is-current' : ''}`} title={tab.title} onClick={() => { if (selected) setCollapsed(!collapsed); else { setActive(tab.id); setCollapsed(false) } }}>
        <i className="composer-tab-dot" aria-hidden="true" /><span className={tab.label ? 'has-parts' : undefined}>{tab.label ?? tab.title}</span><ChevronDown size={14} className="composer-tab-chevron" aria-hidden="true" />
      </button>
    })}
    {folded.length > 0 && <button type="button" role="tab" aria-selected={moreOpen} aria-controls="composer-tab-panel" className={`composer-tab is-more${moreOpen ? ' is-current' : ''}`} onClick={() => { if (active === moreID) setCollapsed(!collapsed); else { setActive(moreID); setCollapsed(false) } }}>
      <em>+{folded.length}</em><span>{zh ? `还有 ${folded.length} 件等你` : `${folded.length} more for you`}</span><ChevronDown size={14} className="composer-tab-chevron" aria-hidden="true" />
    </button>}
  </div>
  const panel = collapsed ? null : <div id="composer-tab-panel" className="composer-tab-body" role="tabpanel">{moreOpen
    ? <div className="composer-tabs-list">{folded.map(tab => <button type="button" key={tab.id} className={`composer-tabs-list-row is-${tab.tone || 'neutral'}`} onClick={() => { setActive(tab.id); setCollapsed(false) }}><i aria-hidden="true" /><span>{tab.title}</span><small>{ageText(tab.since, zh)}</small></button>)}</div>
    : current.body}</div>
  return { strip, panel }
}

// 最常见的标签内容：一句说明加最多两个按钮。
export function TabRow({ text, actions, children }: { text?: string; actions?: Array<{ label: string; primary?: boolean; disabled?: boolean; onClick: () => void }>; children?: ReactNode }) {
  return <>
    <div className="composer-tab-row">
      {text && <p>{text}</p>}
      {!!actions?.length && <div className="composer-tab-actions">{actions.map(action => <button key={action.label} type="button" className={action.primary ? 'primary' : ''} disabled={action.disabled} onClick={action.onClick}>{action.label}</button>)}</div>}
    </div>
    {children}
  </>
}
