import { useEffect, useRef, useState } from 'react'
import { Check, ChevronDown, Hand, LockKeyhole, ShieldAlert, ShieldCheck } from 'lucide-react'
import './permission-mode-picker.css'

export type TaskPermissionMode = 'ask' | 'auto' | 'full'
// 能不设沙箱运行的运行时（与后端 task.SupportsFullAccess 一致）。
export const supportsFullAccess = (runtime: string) => runtime === 'codex' || runtime === 'deepseek' || runtime === 'grok'
const draftKey = 'milo.task.draft.permission-mode'

export function usePermissionModeDraft() {
  const [mode, setMode] = useState<TaskPermissionMode>(() => {
    try { const value = localStorage.getItem(draftKey); return value === 'ask' || value === 'full' ? value : 'auto' } catch { return 'auto' }
  })
  function choose(value: TaskPermissionMode) { setMode(value); try { localStorage.setItem(draftKey, value) } catch { /* Keep this draft selection in memory. */ } }
  return { mode, choose }
}

// 三种权限模式；模型面板底部和自动化表单共用。
export type PermissionOption = { value: TaskPermissionMode; title: string; description: string; icon: typeof Hand; warning?: boolean }
export function permissionOptions(zh: boolean): PermissionOption[] {
  return [
    { value: 'ask', title: zh ? '请求批准' : 'Ask for approval', description: zh ? '编辑外部文件和使用网络时始终询问' : 'Always ask before external file edits or network access', icon: Hand },
    { value: 'auto', title: zh ? '帮我批准' : 'Review approvals', description: zh ? '仅对检测到的风险操作请求批准' : 'Ask only when an operation is judged risky', icon: ShieldCheck },
    { value: 'full', title: zh ? '完全访问权限' : 'Full access', description: zh ? '可不受限制地访问网络和电脑文件' : 'Allow unrestricted network and computer file access', icon: ShieldAlert, warning: true },
  ]
}

export function PermissionModePicker({ value, choose, runtime, locked, disabled, zh }: { value: TaskPermissionMode; choose: (value: TaskPermissionMode) => void; runtime: string; locked: boolean; disabled: boolean; zh: boolean }) {
  const [open, setOpen] = useState(false), root = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null)
  const options = permissionOptions(zh)
  const selected = options.find(option => option.value === value) || options[1]
  useEffect(() => { if (!open) return; function outside(event: PointerEvent) { if (!root.current?.contains(event.target as Node)) setOpen(false) }; document.addEventListener('pointerdown', outside); return () => document.removeEventListener('pointerdown', outside) }, [open])
  const unsupportedFull = !supportsFullAccess(runtime), Icon = selected.icon
  useEffect(() => { if (!locked && unsupportedFull && value === 'full') choose('auto') }, [locked, unsupportedFull, value, choose])
  return <div className="permission-mode-picker" ref={root} onKeyDown={event => { if (event.key === 'Escape') { setOpen(false); trigger.current?.focus() } }}>
    {locked ? <span className="permission-mode-locked" tabIndex={0}><LockKeyhole size={13} /><Icon size={15} /><span>{selected.title}</span></span> : <button ref={trigger} type="button" className={`permission-mode-trigger ${selected.warning ? 'is-warning' : ''}`} disabled={disabled} aria-expanded={open} aria-haspopup="menu" onClick={() => setOpen(!open)}><Icon size={16} /><span>{selected.title}</span><ChevronDown size={14} /></button>}
    {open && !locked && <div className="permission-mode-menu" role="menu" aria-label={zh ? '权限模式' : 'Permission mode'}>{options.map(option => { const OptionIcon = option.icon, unavailable = option.value === 'full' && unsupportedFull; return <button type="button" role="menuitemradio" aria-checked={option.value === value} disabled={disabled || unavailable} className={option.warning ? 'is-warning' : ''} key={option.value} title={unavailable ? (zh ? '当前运行器不支持完全访问模式' : 'Full access is not supported by this runtime') : undefined} onClick={() => { choose(option.value); setOpen(false); trigger.current?.focus() }}><OptionIcon size={18} /><span><strong>{option.title}</strong><small>{unavailable ? (zh ? '当前运行器不支持此模式' : 'Not supported by this runtime') : option.description}</small></span>{option.value === value && <Check size={16} />}</button> })}</div>}
  </div>
}
