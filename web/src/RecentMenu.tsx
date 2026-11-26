import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { MoreHorizontal, Pin } from 'lucide-react'
import { useI18n } from './i18n'
import './confirmation.css'
export type RecentAction = 'pin' | 'rename' | 'duplicate' | 'archive' | 'delete'
// 任务菜单分组：标识与命名、派生副本、收纳与销毁各成一组。
// 不提供「复制任务」（用户 11-26：不需要）；后端动作保留，界面不再给入口。
const menuGroups: RecentAction[][] = [['pin', 'rename'], ['archive', 'delete']]
export function RecentMenu({ name, pinned, indicator = true, maxNameLength, act }: { name: string; pinned?: boolean; indicator?: boolean; maxNameLength?: number; act: (action: RecentAction, name?: string) => Promise<void> }) {
  const { locale } = useI18n(); const zh = locale.startsWith('zh')
  const [open, setOpen] = useState(false), [busy, setBusy] = useState(false), [error, setError] = useState('')
  const [confirmation, setConfirmation] = useState<'rename' | 'archive' | 'delete' | null>(null)
  const [draftName, setDraftName] = useState(''), [invalidName, setInvalidName] = useState(false)
  const root = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null), dialog = useRef<HTMLDialogElement>(null), cancel = useRef<HTMLButtonElement>(null), nameInput = useRef<HTMLInputElement>(null)
  const submitting = useRef(false), mounted = useRef(true)
  const titleId = useId(), descriptionId = useId(), inputId = useId(), errorId = useId()
  const labels = { pin: pinned ? (zh ? '取消置顶' : 'Unpin') : (zh ? '置顶' : 'Pin'), rename: zh ? '重命名' : 'Rename', duplicate: zh ? '复制任务' : 'Duplicate', archive: zh ? '归档' : 'Archive', delete: zh ? '删除' : 'Delete' }
  useEffect(() => { mounted.current = true; return () => { mounted.current = false } }, [])
  useEffect(() => { if (!open) return; const close = (e: PointerEvent) => { if (!root.current?.contains(e.target as Node) && !submitting.current) setOpen(false) }; document.addEventListener('pointerdown', close); root.current?.querySelector<HTMLButtonElement>('[role=menuitem]')?.focus(); return () => document.removeEventListener('pointerdown', close) }, [open])
  useEffect(() => {
    if (!confirmation) return
    const element = dialog.current!
    element.showModal()
    if (confirmation === 'rename') { nameInput.current?.focus(); nameInput.current?.select() }
    else cancel.current?.focus()
    return () => { element.close(); trigger.current?.focus() }
  }, [confirmation])
  function dismiss() { if (submitting.current) return; dialog.current?.close(); setConfirmation(null); setError(''); trigger.current?.focus() }
  async function execute(action: RecentAction, next?: string) {
    if (submitting.current) return
    submitting.current = true; setBusy(true); setError('')
    try { await act(action, next); if (mounted.current) { dialog.current?.close(); setConfirmation(null); setOpen(false); trigger.current?.focus() } }
    catch (e) { if (mounted.current) setError(e instanceof Error ? e.message : (zh ? '操作失败，请重试。' : 'Something went wrong. Please try again.')) }
    finally { submitting.current = false; if (mounted.current) setBusy(false) }
  }
  async function choose(action: RecentAction) {
    if (submitting.current) return
    if (action === 'rename' || action === 'delete' || action === 'archive') { setOpen(false); setError(''); setInvalidName(false); setDraftName(name); setConfirmation(action); return }
    await execute(action)
  }
  function submitConfirmation() {
    if (!confirmation || submitting.current) return
    if (confirmation === 'rename') {
      const next = draftName.trim()
      if (!next) { setInvalidName(true); setError(zh ? '名称不能为空' : 'Name is required'); nameInput.current?.focus(); return }
      // 按 Unicode 码点计数，与后端 RuneCountInString 一致，避免截断输入。
      if (maxNameLength !== undefined && Array.from(next).length > maxNameLength) { setInvalidName(true); setError(zh ? `名称不能超过 ${maxNameLength} 个字符` : `Name must not exceed ${maxNameLength} characters`); nameInput.current?.focus(); return }
      void execute('rename', next)
    } else void execute(confirmation, confirmation === 'delete' ? name : undefined)
  }
  return <div className="recent-actions" ref={root} onKeyDown={e => { if (e.key === 'Escape' && !submitting.current && !confirmation) { setOpen(false); trigger.current?.focus() }; if (open && ['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) { e.preventDefault(); const items = Array.from(root.current!.querySelectorAll<HTMLButtonElement>('[role=menuitem]')); const index = items.indexOf(document.activeElement as HTMLButtonElement); items[e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1 : (index + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]?.focus() } }}>
    {pinned && indicator && <Pin size={12} aria-label={zh ? '已置顶' : 'Pinned'} />}
    <button ref={trigger} className="recent-trigger" aria-label={`${zh ? '更多操作' : 'More actions'}: ${name}`} title={zh ? '更多操作' : 'More actions'} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}><MoreHorizontal size={16} /></button>
    {open && <>
      <button type="button" className="recent-menu-backdrop" tabIndex={-1} aria-label={zh ? '关闭会话操作' : 'Close conversation actions'} onPointerDown={() => { if (!submitting.current) setOpen(false) }} />
      <div className="recent-menu" style={{ left: Math.max(8, Math.min((trigger.current?.getBoundingClientRect().right ?? 200) - 204, window.innerWidth - 212)), top: Math.max(8, Math.min(trigger.current?.getBoundingClientRect().bottom ?? 80, window.innerHeight - 290)) }} role="menu" aria-label={name}>{menuGroups.map((group, index) => <div className="recent-menu-group" key={index}>{group.map(action => <button role="menuitem" key={action} disabled={busy} className={`recent-menu-item ${action === 'delete' ? 'danger' : ''}`} onClick={() => void choose(action)}>{labels[action]}</button>)}</div>)}{error && <p role="alert">{error}</p>}</div>
    </>}
    {confirmation && createPortal(<dialog ref={dialog} className="confirmation-dialog" aria-modal="true" aria-labelledby={titleId} aria-describedby={descriptionId} aria-busy={busy} onCancel={e => { e.preventDefault(); dismiss() }} onKeyDown={e => { e.stopPropagation(); if (e.key === 'Escape') { e.preventDefault(); dismiss() } }}>
      <form noValidate onSubmit={e => { e.preventDefault(); submitConfirmation() }}>
        <h2 id={titleId}>{labels[confirmation]}{confirmation === 'rename' ? '' : zh ? '？' : '?'}</h2>
        <p id={descriptionId}>{confirmation === 'rename'
          ? zh ? `为「${name}」输入新名称。` : `Enter a new name for “${name}”.`
          : confirmation === 'delete'
            ? zh ? `「${name}」在 Milo 中保存的记录、消息、执行历史和文件将永久删除，无法恢复。外部仓库和桌面文件不受影响。` : `“${name}” and its Milo-stored records, messages, execution history and files will be permanently deleted. This cannot be undone. External repository and Desktop files are not affected.`
            : zh ? `「${name}」将从最近列表隐藏。记录和文件保留，可恢复。` : `“${name}” will be hidden from recents. Records and files are preserved and can be restored.`}</p>
        {confirmation === 'rename' && <div className="confirmation-field">
          <label htmlFor={inputId}>{zh ? '名称' : 'Name'}</label>
          <input ref={nameInput} id={inputId} value={draftName} required disabled={busy} aria-invalid={invalidName} aria-describedby={error ? errorId : undefined} onChange={e => { setDraftName(e.target.value); setInvalidName(false); setError('') }} />
        </div>}
        {error && <p id={errorId} className="confirmation-error" role="alert">{error}</p>}
        <div className="confirmation-actions"><button ref={cancel} type="button" disabled={busy} onClick={dismiss}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className={confirmation === 'delete' ? 'confirmation-danger' : 'confirmation-accept'} disabled={busy}>{busy ? (zh ? '处理中…' : 'Working…') : labels[confirmation]}</button></div>
      </form>
    </dialog>, document.body)}
  </div>
}
