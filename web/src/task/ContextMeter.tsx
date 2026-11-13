import { useId } from 'react'
import { formatTokens } from './effort'
import './effort-context.css'

// 上下文用量圆环：会话最近一次模型调用占用的上下文和模型窗口。快满时 CLI 会压缩对话，较早的细节可能丢失。
// 悬停或键盘聚焦时弹出卡片显示具体用量；不用原生 title，桌面客户端的 WebView 不显示它。
// window 为 0 表示窗口还不知道（Claude Code 在一轮结束时才报告）：先只显示已用 tokens，圆环留空。
export function ContextMeter({ zh, used, window }: { zh: boolean; used: number; window: number }) {
  const id = useId()
  const known = window > 0
  const ratio = known ? Math.min(1, Math.max(0, used / window)) : 0
  const percent = Math.round(ratio * 100)
  const level = ratio >= 0.9 ? 'danger' : ratio >= 0.7 ? 'warning' : 'normal'
  // 用量统一写成 903K / 1M 这样的短格式，和 CLI 的说法一致。
  const amount = known ? `${formatTokens(used, false)} / ${formatTokens(window, false)} tokens` : `${formatTokens(used, false)} tokens`
  const usedText = known ? (zh ? `已使用 ${percent}%` : `${percent}% used`) : (zh ? '窗口大小将在本轮结束后显示' : 'Window size appears after this turn')
  const note = level === 'normal' ? '' : (zh ? '接近上限时会自动压缩对话' : 'The conversation is compacted near the limit')
  const radius = 8, circumference = 2 * Math.PI * radius
  return <span className={`context-meter context-meter-${level}`} tabIndex={0} aria-label={`${zh ? '上下文窗口' : 'Context window'}：${usedText}，${amount}${note ? `，${note}` : ''}`} aria-describedby={id}>
    <svg width="20" height="20" viewBox="0 0 20 20" aria-hidden="true">
      <circle cx="10" cy="10" r={radius} className="context-meter-track" />
      {known && <circle cx="10" cy="10" r={radius} className="context-meter-value" strokeDasharray={`${circumference * ratio} ${circumference}`} transform="rotate(-90 10 10)" />}
    </svg>
    <span id={id} className="context-popover" role="tooltip">
      <b>{zh ? '上下文窗口' : 'Context window'}</b>
      <span>{usedText}</span>
      <small>{amount}</small>
      {note && <em>{note}</em>}
    </span>
  </span>
}
