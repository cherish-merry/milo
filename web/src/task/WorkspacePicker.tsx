import { useEffect, useRef, useState } from 'react'
import { ChevronDown, LockKeyhole, Plus, Search, X } from 'lucide-react'
import { FolderIcon as Folder } from '../ui/MiloIcons'
import { request } from '../api'
import { pathExample } from '../platform'
import { useMenuFit } from './useMenuFit'
import './workspace-picker.css'
// device 为空表示目录在运行 Milo 的电脑上；managed 是 Milo 为任务在设备上新建的目录。
export type TaskWorkspaceDirectory = { id: string; name: string; path: string; updated_at: string; device?: string; managed?: boolean }
const draftKey = 'milo.task.draft.workspace'
export function useWorkspaceDraft() {
  const [workspace, setWorkspace] = useState<TaskWorkspaceDirectory | undefined>(() => {
    try { const value = JSON.parse(localStorage.getItem(draftKey) || 'null'); return value && typeof value.id === 'string' && typeof value.name === 'string' ? value : undefined } catch { return undefined }
  })
  function choose(value?: TaskWorkspaceDirectory) { setWorkspace(value); try { if (value) localStorage.setItem(draftKey, JSON.stringify(value)); else localStorage.removeItem(draftKey) } catch { /* 无法持久化时仍保留本轮选择。 */ } }
  // 记住的目录可能已经不在这台电脑的列表里（被移除了，或者手机换连了另一台电脑）：同一路径还在就换成现在的那一条，
  // 否则回到默认，免得发消息时才报「工作空间不存在」。问不到列表时保持原样。
  useEffect(() => {
    const saved = workspace
    if (!saved || saved.managed) return
    let current = true
    void workspaceRequest<{ workspaces: TaskWorkspaceDirectory[] }>(saved.device ? `?device=${encodeURIComponent(saved.device)}` : '').then(result => {
      if (!current || result.workspaces.some(item => item.id === saved.id)) return
      choose(result.workspaces.find(item => item.path === saved.path && (item.device || '') === (saved.device || '')))
    }).catch(() => { /* 保持原样 */ })
    return () => { current = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  return { workspace, choose }
}
const workspaceRequest = <T,>(path = '', body?: unknown) => request<T>(`/api/workspaces${path}`, body === undefined ? {} : { method: 'POST', headers: { 'X-Milo-Workspace': '1' }, body: JSON.stringify(body) })
// label：按钮上固定显示的字（比如群里的「添加目录」），选完不显示所选目录。
export function WorkspacePicker({ value, choose, locked, disabled, zh, device = '', label }: { value?: TaskWorkspaceDirectory; choose: (value?: TaskWorkspaceDirectory) => void; locked: boolean; disabled: boolean; zh: boolean; device?: string; label?: string }) {
  const [open, setOpen] = useState(false), [query, setQuery] = useState(''), [items, setItems] = useState<TaskWorkspaceDirectory[]>([])
  const [busy, setBusy] = useState(false), [error, setError] = useState(''), [native, setNative] = useState(false)
  const [mode, setMode] = useState<'list' | 'create' | 'path'>('list'), [name, setName] = useState(''), [path, setPath] = useState('')
  const root = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null)
  function close() { setOpen(false); trigger.current?.focus() }
  useEffect(() => {
    if (!open || locked) return
    let current = true; setBusy(true); setError('')
    void workspaceRequest<{ workspaces: TaskWorkspaceDirectory[]; native_picker: boolean }>(device ? `?device=${encodeURIComponent(device)}` : '').then(result => { if (current) { setItems(result.workspaces); setNative(result.native_picker) } }).catch(e => { if (current) setError((e as Error).message) }).finally(() => { if (current) setBusy(false) })
    return () => { current = false }
  }, [open, locked, device])
  useEffect(() => {
    if (!open) return
    function outside(event: PointerEvent) { if (!root.current?.contains(event.target as Node)) setOpen(false) }
    document.addEventListener('pointerdown', outside); return () => document.removeEventListener('pointerdown', outside)
  }, [open])
  function select(item?: TaskWorkspaceDirectory) { choose(item); close() }
  async function save(create: boolean) {
    setBusy(true); setError('')
    try { select(await workspaceRequest<TaskWorkspaceDirectory>('', { device, name, path, create })) }
    catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  async function pick() {
    if (!native) { setMode('path'); return }
    setBusy(true); setError('')
    try { const item = await workspaceRequest<TaskWorkspaceDirectory | { cancelled: boolean }>('/pick', { device }); if ('id' in item) select(item) }
    catch (e) { setError((e as Error).message); setMode('path') } finally { setBusy(false) }
  }
  const title = label || value?.name || (locked ? (zh ? '默认工作空间' : 'Default workspace') : (zh ? '选择工作空间' : 'Choose workspace'))
  // 目录可能在另一台设备上：按钮和说明都写明是哪台机器，免得把设备路径当成本机路径。
  const openFolder = device ? (zh ? `在 ${device} 上选择文件夹` : `Choose a folder on ${device}`) : (zh ? '打开本地文件夹' : 'Open local folder')
  const createNote = device ? (zh ? `在 ${device} 的 Milo 目录下创建独立文件夹。` : `Creates a separate folder under Milo’s directory on ${device}.`) : (zh ? '在 Milo 数据目录下创建独立文件夹。' : 'Creates a separate folder under Milo’s data directory.')
  const pathNote = device ? (zh ? `请输入设备 ${device} 上已有目录的绝对路径；不会上传文件。` : `Enter an existing absolute directory path on ${device}. No files are uploaded.`) : (zh ? '浏览器不能读取本地绝对路径。请输入运行 Milo 的电脑上已有目录的绝对路径；不会上传文件，也不会使用浏览器文件夹名称冒充路径。' : 'Browsers cannot read absolute local paths. Enter an existing absolute directory path on the computer running Milo. No files are uploaded.')
  const pathLabel = device ? (zh ? `${device} 上的绝对目录路径` : `Absolute directory path on ${device}`) : (zh ? '服务端绝对目录路径' : 'Absolute server directory path')
  const popover = useRef<HTMLDivElement>(null)
  useMenuFit(popover, open)
  return <div className="workspace-picker" ref={root} onKeyDown={event => { if (event.key === 'Escape') { event.stopPropagation(); close() } }}>
    <button ref={trigger} type="button" className="workspace-trigger" disabled={disabled && !locked} aria-expanded={open} aria-haspopup="dialog" title={value?.path || title} onClick={() => { setMode('list'); setQuery(''); setOpen(!open) }}><Folder size={16} /><span>{title}</span>{locked ? <LockKeyhole size={12} /> : <ChevronDown size={14} />}</button>
    {open && <div ref={popover} className="workspace-popover" role="dialog" aria-label={zh ? '工作空间' : 'Workspace'}>
      <button type="button" className="workspace-close" aria-label={zh ? '关闭工作空间选择' : 'Close workspace picker'} onClick={close}><X size={16} /></button>
      {locked ? <div className="workspace-fixed"><strong>{title}</strong><p>{value?.path || (zh ? '沿用本任务原有独立执行目录。' : 'Uses this task’s original execution directory.')}</p><small>{zh ? '工作空间在任务创建后固定。要切换目录，请新建任务；当前草稿不会丢失。' : 'Workspace is fixed when a task is created. Start a new task to change directories; your draft is preserved.'}</small></div> : <>
        {mode === 'list' ? <>
          <label className="workspace-search"><Search size={18} /><input autoFocus aria-label={zh ? '搜索工作空间' : 'Search workspaces'} placeholder={zh ? '搜索工作空间' : 'Search workspaces'} value={query} onChange={e => setQuery(e.target.value)} /></label>
          <div className="workspace-recents" aria-label={zh ? '最近工作空间' : 'Recent workspaces'}>{items.filter(item => `${item.name} ${item.path}`.toLowerCase().includes(query.toLowerCase())).map(item => <button type="button" disabled={busy || disabled} key={item.id} title={item.path} onClick={() => select(item)}><Folder size={18} /><span>{item.name}<small>{item.path}</small></span>{value?.id === item.id && <span aria-label={zh ? '已选择' : 'Selected'}>✓</span>}</button>)}{!busy && !items.length && !error && <p>{zh ? '暂无最近工作空间' : 'No recent workspaces'}</p>}</div>
          <div className="workspace-actions"><button type="button" disabled={busy || disabled} onClick={() => { setName(''); setMode('create') }}><Plus size={19} />{zh ? '新建工作空间' : 'Create workspace'}</button><button type="button" disabled={busy || disabled} onClick={() => void pick()}><Folder size={18} />{openFolder}</button>{value && <button type="button" disabled={busy || disabled} onClick={() => select()}>{zh ? '使用默认工作空间' : 'Use default workspace'}</button>}</div>
        </> : <form className="workspace-form" onSubmit={event => { event.preventDefault(); void save(mode === 'create') }}><div className="workspace-form-head"><span className="workspace-form-icon" aria-hidden="true">{mode === 'create' ? <Plus size={16} /> : <Folder size={16} />}</span><div><strong>{mode === 'create' ? (zh ? '新建工作空间' : 'Create workspace') : openFolder}</strong><p>{mode === 'create' ? createNote : pathNote}</p></div></div><label><span>{zh ? '名称' : 'Name'}<small>{zh ? '可选' : 'Optional'}</small></span><input autoFocus value={name} maxLength={80} placeholder={zh ? '例如：周报整理' : 'e.g. Weekly report'} onChange={e => setName(e.target.value)} /></label>{mode === 'path' && <label><span>{pathLabel}</span><input required value={path} onChange={e => setPath(e.target.value)} placeholder={pathExample} /></label>}<div className="workspace-form-actions"><button type="button" disabled={busy} onClick={() => setMode('list')}>{zh ? '返回' : 'Back'}</button><button type="submit" className="is-primary" disabled={busy || disabled}>{mode === 'create' ? (zh ? '创建' : 'Create') : (zh ? '确认' : 'Confirm')}</button></div></form>}
        {busy && <p role="status">{zh ? '正在处理…' : 'Working…'}</p>}{error && <p role="alert" className="workspace-error">{error}</p>}
      </>}
    </div>}
  </div>
}
