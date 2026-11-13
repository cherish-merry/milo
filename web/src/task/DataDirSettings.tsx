import { useEffect, useRef, useState, type FormEvent } from 'react'
import { CircleAlert, CircleCheck, FolderOpen, LoaderCircle, RotateCcw, TriangleAlert } from 'lucide-react'
import { ApiError, request } from '../api'
import './task-data-settings.css'

// 数据目录：任务、上传文件、自动化、工作空间分组和系统配置（模型、连接器、Prompt、Flow 模板、日志）都存在这里，
// 默认 ~/.milo，可以换到别的文件夹。重新打开 Milo 后生效，不迁移：原来的数据留在原处，切回去仍能看到。
type Summary = { tasks: number; automations: number }
// dir 是正在使用的目录；next 是重新打开后要用的目录，没有待生效的更改时为空。
type DataDirView = { dir: string; default_dir: string; custom: boolean; next?: string; summary: Summary; error?: string; native_picker: boolean }
type Status = { kind: 'success' | 'error'; text: string }
const headers = { 'X-Milo-Workspace': '1' }
const endpoint = '/api/settings/data-dir'

function friendly(error: unknown, zh: boolean) {
  if (error instanceof ApiError && (error.status === 404 || error.status === 405)) return zh ? '后端还是旧版本，不支持设置数据目录。请重新构建并重启后端后再试。' : 'The backend is outdated and cannot change the data directory. Rebuild and restart it, then try again.'
  return (error as Error).message
}

export function DataDirSettings({ zh }: { zh: boolean }) {
  const [view, setView] = useState<DataDirView>(), [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState<'' | 'pick' | 'save' | 'reset'>(''), [status, setStatus] = useState<Status>()
  const [manual, setManual] = useState(false), [path, setPath] = useState(''), [invalid, setInvalid] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  function apply(value: DataDirView) {
    // 旧版后端可能返回别的内容：不认识就当作不支持，不影响设置页其他部分。
    if (!value || typeof value.dir !== 'string') throw new ApiError('unsupported', 404)
    setView({ ...value, summary: value.summary || { tasks: 0, automations: 0 } })
  }
  useEffect(() => {
    const abort = new AbortController()
    request<DataDirView>(endpoint, { signal: abort.signal }).then(apply).catch(e => { if (!abort.signal.aborted) setStatus({ kind: 'error', text: friendly(e, zh) }) }).finally(() => { if (!abort.signal.aborted) setLoading(false) })
    return () => abort.abort()
  }, [zh])
  useEffect(() => { if (manual) input.current?.focus() }, [manual])

  function count(summary: Summary) {
    const parts = [zh ? `${summary.tasks} 个任务` : `${summary.tasks} task${summary.tasks === 1 ? '' : 's'}`]
    if (summary.automations) parts.push(zh ? `${summary.automations} 个自动化` : `${summary.automations} automation${summary.automations === 1 ? '' : 's'}`)
    return parts.join(' · ')
  }
  async function use(dir: string, action: 'pick' | 'save' | 'reset') {
    if (!view) return
    setBusy(action); setStatus(undefined)
    try {
      const value = await request<DataDirView>(endpoint, { method: 'PUT', headers, body: JSON.stringify({ dir }) })
      apply(value); setManual(false); setPath('')
      const text = !value.next ? (zh ? '已保存，继续使用当前目录。' : 'Saved. Milo keeps using the current directory.')
        : value.custom ? (zh ? '已保存，重新打开 Milo 后改用新目录。' : 'Saved. Milo switches to the new directory after you reopen it.')
        : (zh ? '已保存，重新打开 Milo 后恢复默认目录。' : 'Saved. Milo returns to the default directory after you reopen it.')
      setStatus({ kind: 'success', text })
    } catch (e) { setStatus({ kind: 'error', text: friendly(e, zh) }) } finally { setBusy('') }
  }
  async function pick() {
    if (!view?.native_picker) { setManual(true); return }
    setBusy('pick'); setStatus(undefined)
    try {
      const result = await request<{ path?: string; cancelled?: boolean }>(`${endpoint}/pick`, { method: 'POST', headers, body: '{}' })
      if (result.path) await use(result.path, 'pick'); else setBusy('')
    } catch (e) { setStatus({ kind: 'error', text: friendly(e, zh) }); setBusy('') }
  }
  function submit(event: FormEvent) {
    event.preventDefault()
    const target = path.trim()
    if (!/^([a-zA-Z]:[\\/]|\\\\|\/|~\/)/.test(target)) { setInvalid(true); setStatus({ kind: 'error', text: zh ? '请填写绝对路径，例如 /Volumes/Data/Milo。' : 'Enter an absolute path, for example /Volumes/Data/Milo.' }); return }
    setInvalid(false); void use(target, 'save')
  }

  const disabled = loading || !!busy || !view
  // 徽标说明正在使用的目录是不是默认目录；「恢复默认」看的是已保存的选择。
  const custom = !!view && view.dir !== view.default_dir
  const spinner = <LoaderCircle size={16} className="spin" aria-hidden="true"/>
  return <section className="task-data-settings" aria-labelledby="task-data-title">
    <h2 id="task-data-title">{zh ? '数据目录' : 'Data directory'}</h2>
    <p>{zh ? '任务、上传的文件、自动化、工作空间分组，以及模型、连接器、Prompt、Flow 模板和日志都存在这里。换目录后重新打开 Milo 生效，原来的数据不会移动。' : 'Tasks, uploaded files, automations, workspace groups, models, connectors, prompts, Flow templates and logs all live here. A new directory takes effect after you reopen Milo; existing data is not moved.'}</p>
    <div className="settings-card task-data-card">
      <div className="task-data-main">
        <span className="task-data-icon" aria-hidden="true"><FolderOpen size={20}/></span>
        <div className="task-data-text">
          {view ? <code className="task-data-path" title={view.dir}>{view.dir}</code> : <span className="task-data-skeleton" aria-label={zh ? '正在读取' : 'Loading'}/>}
          {view && <span className="task-data-meta"><span className={`task-data-badge${custom ? ' is-custom' : ''}`}>{custom ? (zh ? '自定义' : 'Custom') : (zh ? '默认' : 'Default')}</span><span>{count(view.summary)}</span>{!manual && <><span aria-hidden="true">·</span><button type="button" className="task-data-link" disabled={disabled} onClick={() => setManual(true)}>{zh ? '手动输入路径' : 'Enter a path'}</button></>}</span>}
        </div>
        <div className="task-data-actions">
          {view?.custom && <button type="button" className="task-data-ghost" disabled={disabled} onClick={() => void use('', 'reset')}>{busy === 'reset' ? spinner : <RotateCcw size={16} aria-hidden="true"/>}{zh ? '恢复默认' : 'Use default'}</button>}
          <button type="button" className="task-data-primary" disabled={disabled} onClick={() => void pick()}>{busy === 'pick' ? spinner : <FolderOpen size={16} aria-hidden="true"/>}{zh ? '选择文件夹…' : 'Choose folder…'}</button>
        </div>
      </div>
      {busy === 'pick' && <p className="task-data-hint" role="status">{zh ? '请在弹出的窗口里选择文件夹。' : 'Choose a folder in the dialog that just opened.'}</p>}
      {manual && <form className="task-data-manual" onSubmit={submit}>
        <input ref={input} aria-label={zh ? '数据目录路径' : 'Data directory path'} aria-invalid={invalid || undefined} spellCheck={false} placeholder={custom ? view?.dir : (zh ? '例如 /Volumes/Data/Milo' : 'e.g. /Volumes/Data/Milo')} value={path} disabled={!!busy} onChange={event => { setPath(event.target.value); setInvalid(false) }} onKeyDown={event => { if (event.key === 'Escape') { setManual(false); setInvalid(false) } }}/>
        <button type="button" className="task-data-ghost" disabled={!!busy} onClick={() => { setManual(false); setInvalid(false); setPath('') }}>{zh ? '取消' : 'Cancel'}</button>
        <button type="submit" className="task-data-primary" disabled={!!busy || !path.trim()}>{busy === 'save' ? spinner : null}{zh ? '使用这个目录' : 'Use this directory'}</button>
      </form>}
      {view?.error && <p className="task-data-status is-warning" role="alert"><TriangleAlert size={16} aria-hidden="true"/><span>{view.error}</span></p>}
      {status && <p className={`task-data-status is-${status.kind}`} role={status.kind === 'error' ? 'alert' : 'status'}>{status.kind === 'error' ? <CircleAlert size={16} aria-hidden="true"/> : <CircleCheck size={16} aria-hidden="true"/>}<span>{status.text}</span></p>}
      {view?.next && <p className="task-data-footnote">{zh ? `重新打开 Milo 后改用 ${view.next}；当前目录里的数据原样保留，不会移动。` : `After you reopen Milo it uses ${view.next}; data in the current directory stays where it is.`}</p>}
    </div>
  </section>
}
