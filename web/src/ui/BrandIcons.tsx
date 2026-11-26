import { useId } from 'react'
import { Monitor } from 'lucide-react'
import { claudeCodePaths, codexPaths, deepseekPaths, grokPaths, type IconPath } from './runtimeIconPaths'
import './brand-icons.css'

// Milo 标志：小写 m 的两道拱，最后一笔收成一个圆点——任务分步走完，最后一点是验收交付。
// 画在 512 画布上；glyph 只有笔画（跟随 currentColor），MiloMark 带靛蓝渐变底。
export function MiloGlyph({ size = 16, className }: { size?: number; className?: string }) {
  return <svg className={className} width={size} height={size} viewBox="0 0 512 512" aria-hidden="true" focusable="false">
    <g transform="translate(0 -20)" fill="none" stroke="currentColor" strokeWidth="46" strokeLinecap="round" strokeLinejoin="round"><path d="M150 364V256a53 53 0 0 1 106 0v108" /><path d="M256 256a53 53 0 0 1 106 0" /></g>
    <circle cx="362" cy="340" r="30" fill="currentColor" />
  </svg>
}

// 应用图标：渐变方块 + 顶部高光 + 白色标志。cloud 加一个云朵角标，表示 Milo Cloud。
export function MiloMark({ size = 24, cloud = false, className = '', label }: { size?: number; cloud?: boolean; className?: string; label?: string }) {
  const id = useId().replace(/:/g, '')
  return <span className={`milo-mark ${cloud ? 'has-cloud' : ''} ${className}`} style={{ width: size, height: size }} role={label ? 'img' : undefined} aria-label={label} aria-hidden={label ? undefined : true}>
    <svg width={size} height={size} viewBox="0 0 512 512" focusable="false">
      <defs>
        <linearGradient id={`${id}-bg`} x1="0" y1="0" x2="1" y2="1"><stop offset="0" stopColor="#8a7dff" /><stop offset=".48" stopColor="#5b4ff0" /><stop offset="1" stopColor="#3a2fc4" /></linearGradient>
        <radialGradient id={`${id}-hl`} cx=".3" cy="0" r=".9"><stop offset="0" stopColor="#fff" stopOpacity=".32" /><stop offset=".6" stopColor="#fff" stopOpacity="0" /></radialGradient>
      </defs>
      <rect width="512" height="512" rx="120" fill={`url(#${id}-bg)`} />
      <rect width="512" height="512" rx="120" fill={`url(#${id}-hl)`} />
      <g color="#fff"><g transform="translate(0 -20)" fill="none" stroke="currentColor" strokeWidth="46" strokeLinecap="round" strokeLinejoin="round"><path d="M150 364V256a53 53 0 0 1 106 0v108" /><path d="M256 256a53 53 0 0 1 106 0" /></g><circle cx="362" cy="340" r="30" fill="currentColor" /></g>
    </svg>
    {cloud && size >= 32 && <span className="milo-mark-cloud"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z" /></svg></span>}
  </span>
}

// 运行时 ID → 官方标志。remote（Milo Cloud）用 Milo 自己的标志；不认识的运行时退回通用的显示器图标。
const official: Record<string, { paths: IconPath[]; fill?: string; gradient?: boolean }> = {
  'claude-code': { paths: claudeCodePaths, fill: '#D97757' },
  codex: { paths: codexPaths, gradient: true },
  deepseek: { paths: deepseekPaths, fill: '#4D6BFE' },
  grok: { paths: grokPaths },
}
export const hasRuntimeIcon = (runtime: string) => runtime === 'remote' || runtime in official

// 统一底座：圆角方块用各家品牌色的极浅色调，标志按原色放中间。size 是底座边长。
export function RuntimeIcon({ runtime, size = 24, className = '' }: { runtime: string; size?: number; className?: string }) {
  const id = useId().replace(/:/g, '')
  if (runtime === 'remote') return <MiloMark size={size} className={className} />
  const icon = official[runtime]
  const glyph = Math.round(size * (size >= 40 ? .62 : .66))
  return <span className={`runtime-icon runtime-icon--${icon ? runtime : 'other'} ${className}`} style={{ width: size, height: size }} aria-hidden="true">
    {icon ? <svg width={glyph} height={glyph} viewBox="0 0 24 24" focusable="false">
      {icon.gradient && <defs><linearGradient id={`${id}-g`} gradientUnits="userSpaceOnUse" x1="12" x2="12" y1="3" y2="21"><stop stopColor="#B1A7FF" /><stop offset=".5" stopColor="#7A9DFF" /><stop offset="1" stopColor="#3941FF" /></linearGradient></defs>}
      {icon.paths.map((path, index) => <path key={index} d={path.d} fillRule={path.evenOdd ? 'evenodd' : undefined} clipRule={path.evenOdd ? 'evenodd' : undefined} fill={icon.gradient ? `url(#${id}-g)` : icon.fill || 'currentColor'} />)}
    </svg> : <Monitor size={glyph} />}
  </span>
}

// 叠放的小图标：一个技能能在哪些运行时用。label 给读屏用（图标本身不朗读）。
export function RuntimeStack({ runtimes, size = 20, label }: { runtimes: string[]; size?: number; label: string }) {
  return <span className="runtime-icon-stack" role="img" aria-label={label} title={label}>{runtimes.map(runtime => <RuntimeIcon key={runtime} runtime={runtime} size={size} />)}</span>
}

// 技能、连接器等没有官方标志的条目：取名字前两个字母做字标。
export const initials = (name: string) => (name.replace(/[^\p{L}\p{N}]+/gu, ' ').trim().split(/\s+/).map(word => [...word][0] || '').join('').slice(0, 2) || [...name][0] || '?').toLowerCase()
