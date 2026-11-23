import { useEffect, useId, useMemo, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { ArrowLeft, Brain, Download, Pencil, Plus, Search, Trash2, X } from 'lucide-react'
import { request } from '../api'
import { useConfirmation } from '../Confirmation'
import { MarkdownPreview } from '../MarkdownField'
import './memory.css'

// Milo 自己的长期记忆：按用户一份，Claude Code、Codex、DeepSeek、Grok 在 Milo 任务里共用（各运行时自带的记忆在任务里关掉）。
// 这一页查看、新增、修改、删除记忆，也可以从各运行时已有的旧记忆里挑选导入（只导一次，之后不同步）。

export type MemoryType = 'user' | 'feedback' | 'project' | 'reference'
export type MemoryEntry = {
  name: string; description: string; type: MemoryType; body: string; created: string; updated: string
  source: { task?: string; task_title?: string; runtime?: string; imported?: string }
}
type MemoryCandidate = { id: string; runtime: string; group: string; name: string; description: string; type: MemoryType; body: string; imported: boolean }
type Draft = { name: string; description: string; type: MemoryType; body: string }

const memoryApi = {
  list: () => request<{ entries: MemoryEntry[]; dir: string }>('/api/memory'),
  create: (draft: Draft) => request<{ entry: MemoryEntry }>('/api/memory', { method: 'POST', body: JSON.stringify(draft) }),
  update: (original: string, draft: Draft) => request<{ entry: MemoryEntry }>(`/api/memory/${encodeURIComponent(original)}`, { method: 'PUT', body: JSON.stringify(draft) }),
  remove: (name: string) => request<void>(`/api/memory/${encodeURIComponent(name)}`, { method: 'DELETE' }),
  candidates: () => request<{ candidates: MemoryCandidate[] }>('/api/memory/import'),
  importIDs: (ids: string[]) => request<{ imported: string[]; failed?: string[] }>('/api/memory/import', { method: 'POST', body: JSON.stringify({ ids }) }),
}

const types: MemoryType[] = ['user', 'feedback', 'project', 'reference']
function typeLabel(type: string, zh: boolean) {
  const labels: Record<string, [string, string]> = { user: ['关于你', 'About you'], feedback: ['要求与纠正', 'Feedback'], project: ['项目与工作', 'Projects'], reference: ['资源位置', 'References'] }
  const label = labels[type]
  return label ? (zh ? label[0] : label[1]) : type
}
function runtimeLabel(runtime?: string) {
  return ({ 'claude-code': 'Claude Code', codex: 'Codex', deepseek: 'DeepSeek', grok: 'Grok', remote: 'Milo 推理服务' } as Record<string, string>)[runtime || ''] || runtime || ''
}
function sourceText(entry: MemoryEntry, zh: boolean) {
  const s = entry.source || {}
  if (s.imported === 'user') return zh ? '你手动添加' : 'Added by you'
  if (s.imported) return zh ? `从 ${runtimeLabel(s.runtime || s.imported.split(':')[0])} 的旧记忆导入` : `Imported from ${runtimeLabel(s.runtime || s.imported.split(':')[0])}`
  if (s.runtime) return zh ? `${runtimeLabel(s.runtime)} 在任务「${s.task_title || s.task}」里记下` : `Saved by ${runtimeLabel(s.runtime)} in “${s.task_title || s.task}”`
  return ''
}
// 列表里只写谁记下的，任务名等细节在详情里看。
function shortSource(entry: MemoryEntry, zh: boolean) {
  const s = entry.source || {}
  if (s.imported === 'user') return zh ? '手动添加' : 'Added by you'
  if (s.imported) return zh ? `导入自 ${runtimeLabel(s.runtime || s.imported.split(':')[0])}` : `From ${runtimeLabel(s.runtime || s.imported.split(':')[0])}`
  return runtimeLabel(s.runtime)
}
function when(value: string, zh: boolean) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '' : date.toLocaleString(zh ? 'zh-CN' : 'en-US', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

export function MemoryLibrary({ zh }: { zh: boolean }) {
  const [entries, setEntries] = useState<MemoryEntry[]>([]), [dir, setDir] = useState('')
  const [loading, setLoading] = useState(true), [error, setError] = useState(''), [retry, setRetry] = useState(0)
  const [query, setQuery] = useState(''), [selected, setSelected] = useState<string>()
  const [editing, setEditing] = useState<MemoryEntry | 'new'>(), [importing, setImporting] = useState(false)
  const [notice, setNotice] = useState(''), [busy, setBusy] = useState(false)
  const { confirm, confirmation } = useConfirmation()
  useEffect(() => {
    let current = true
    setLoading(true); setError('')
    memoryApi.list().then(value => { if (current) { setEntries(value.entries); setDir(value.dir) } })
      .catch(e => { if (current) setError((e as Error).message) }).finally(() => { if (current) setLoading(false) })
    return () => { current = false }
  }, [retry])
  const visible = useMemo(() => {
    const q = query.trim().toLowerCase()
    return q ? entries.filter(e => `${e.name} ${e.description} ${e.body}`.toLowerCase().includes(q)) : entries
  }, [entries, query])
  const detail = selected ? entries.find(e => e.name === selected) : undefined
  async function remove(entry: MemoryEntry) {
    if (!await confirm(zh ? `删除记忆「${entry.name}」？之后所有任务都不再用到它，文件会移到记忆目录的 .trash 里。` : `Delete memory “${entry.name}”? No task will use it anymore. The file moves to .trash in the memory folder.`)) return
    setBusy(true); setNotice('')
    try { await memoryApi.remove(entry.name); setSelected(undefined); setRetry(n => n + 1); setNotice(zh ? `已删除「${entry.name}」。` : `Deleted “${entry.name}”.`) }
    catch (e) { setNotice((e as Error).message) } finally { setBusy(false) }
  }
  return <section className="task-skill-library memory-library" aria-label={zh ? '记忆' : 'Memory'}>
    {confirmation}
    {!detail && <div className="task-skill-toolbar">
      <div className="task-skill-search"><Search size={16} aria-hidden="true"/><input aria-label={zh ? '搜索记忆' : 'Search memory'} value={query} onChange={event => setQuery(event.target.value)} placeholder={zh ? '搜索记忆' : 'Search memory'}/>{!!query && <button type="button" className="task-skill-clear" aria-label={zh ? '清除搜索' : 'Clear search'} onClick={() => setQuery('')}><X size={14}/></button>}</div>
      <button type="button" className="skill-import-button" onClick={() => { setNotice(''); setImporting(true) }}><Download size={15}/>{zh ? '导入旧记忆' : 'Import'}</button>
      <button type="button" className="skill-import-button" onClick={() => { setNotice(''); setEditing('new') }}><Plus size={15}/>{zh ? '添加' : 'Add'}</button>
    </div>}
    {notice && <p className="milo-hub-notice" role="status">{notice}</p>}
    {loading ? <p role="status">{zh ? '正在加载…' : 'Loading…'}</p>
      : error ? <div role="alert"><p>{error}</p><button onClick={() => setRetry(n => n + 1)}>{zh ? '重试' : 'Retry'}</button></div>
      : detail ? <MemoryDetail entry={detail} zh={zh} busy={busy} back={() => setSelected(undefined)} edit={() => { setNotice(''); setEditing(detail) }} remove={() => void remove(detail)}/>
      : entries.length ? <>
        <p className="memory-intro">{zh ? 'Claude Code、Codex、DeepSeek、Grok 在 Milo 任务里共用这些记忆；它们各自自带的记忆在 Milo 任务里不用。' : 'Claude Code, Codex, DeepSeek and Grok share these memories in Milo tasks; their own built-in memories are turned off there.'}</p>
        {visible.length ? types.map(type => {
          const group = visible.filter(e => e.type === type)
          if (!group.length) return null
          return <div className="memory-group" key={type}>
            <h2 className="task-skill-heading">{typeLabel(type, zh)}<span>{group.length}</span></h2>
            <ul className="memory-list">{group.map(entry => <li key={entry.name}><button type="button" className="memory-row" onClick={() => setSelected(entry.name)} aria-label={`${zh ? '查看记忆' : 'View memory'} · ${entry.name}`}>
              <span className="memory-row-main"><strong>{entry.name}</strong><span>{entry.description}</span></span>
              <small>{shortSource(entry, zh)} · {when(entry.updated, zh)}</small>
            </button></li>)}</ul>
          </div>
        }) : <div className="task-skill-empty"><p>{zh ? '没有匹配的记忆。' : 'No matching memories.'}</p></div>}
      </>
      : <div className="task-skill-empty memory-empty"><Brain size={22} aria-hidden="true"/><p>{zh ? '还没有记忆。任务里你纠正过的做法、提到的偏好，Agent 会记在这里，之后所有任务和所有运行时都会照着做。也可以「导入旧记忆」，从 Claude Code、Codex、Grok 已有的记忆里挑。' : 'No memories yet. Preferences and corrections from your tasks are saved here and used by every task and runtime afterwards. You can also import from the memories Claude Code, Codex and Grok already have.'}</p>{dir && <p><code>{dir}</code></p>}</div>}
    {editing && <MemoryEditor zh={zh} entry={editing === 'new' ? undefined : editing} close={() => setEditing(undefined)} saved={entry => { setEditing(undefined); setSelected(entry.name); setRetry(n => n + 1); setNotice(zh ? `已保存「${entry.name}」。` : `Saved “${entry.name}”.`) }}/>}
    {importing && <MemoryImportDialog zh={zh} close={() => setImporting(false)} done={names => { setImporting(false); setRetry(n => n + 1); setNotice(zh ? `已导入 ${names.length} 条记忆。` : `Imported ${names.length} memories.`) }}/>}
  </section>
}

function MemoryDetail({ entry, zh, busy, back, edit, remove }: { entry: MemoryEntry; zh: boolean; busy: boolean; back: () => void; edit: () => void; remove: () => void }) {
  return <article className="task-skill-detail memory-detail">
    <header><button className="back-button" aria-label={zh ? '返回记忆列表' : 'Back to memory'} title={zh ? '返回记忆列表' : 'Back to memory'} onClick={back}><ArrowLeft size={15}/></button><div><h3>{entry.name}</h3><small>{typeLabel(entry.type, zh)} · {sourceText(entry, zh)} · {zh ? '更新于' : 'Updated'} {when(entry.updated, zh)}</small></div><div className="flow-card-actions skill-detail-actions"><button className="flow-card-action" disabled={busy} onClick={edit}><Pencil size={15}/>{zh ? '修改' : 'Edit'}</button><button className="flow-card-action" disabled={busy} onClick={remove}><Trash2 size={15}/>{zh ? '删除' : 'Delete'}</button></div></header>
    <p className="task-skill-summary">{entry.description}</p>
    <MarkdownPreview>{entry.body}</MarkdownPreview>
  </article>
}

function MemoryEditor({ zh, entry, close, saved }: { zh: boolean; entry?: MemoryEntry; close: () => void; saved: (entry: MemoryEntry) => void }) {
  const dialog = useRef<HTMLDialogElement>(null), id = useId()
  const [draft, setDraft] = useState<Draft>(() => entry ? { name: entry.name, description: entry.description, type: entry.type, body: entry.body } : { name: '', description: '', type: 'feedback', body: '' })
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  useEffect(() => { const node = dialog.current; if (node && !node.open) node.showModal?.() }, [])
  const set = (patch: Partial<Draft>) => { setDraft(d => ({ ...d, ...patch })); setError('') }
  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true); setError('')
    try { const value = entry ? await memoryApi.update(entry.name, draft) : await memoryApi.create(draft); saved(value.entry) }
    catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  return createPortal(<dialog ref={dialog} className="skill-import-dialog memory-editor" aria-labelledby={`${id}-title`} onCancel={event => { event.preventDefault(); if (!busy) close() }} onKeyDown={event => event.stopPropagation()}>
    <form onSubmit={event => void submit(event)}>
      <header><h2 id={`${id}-title`}>{entry ? (zh ? '修改记忆' : 'Edit memory') : (zh ? '添加记忆' : 'Add memory')}</h2><button type="button" className="skill-dialog-close" aria-label={zh ? '关闭' : 'Close'} disabled={busy} onClick={close}><X size={18}/></button></header>
      <label className="memory-field">{zh ? '名字' : 'Name'}<input required value={draft.name} onChange={e => set({ name: e.target.value })} placeholder="prefer-pnpm" aria-invalid={!!error || undefined}/><small>{zh ? '字母、数字、- 和 _，也是文件名' : 'Letters, digits, - and _; also the file name'}</small></label>
      <label className="memory-field">{zh ? '一句话说明' : 'One-line description'}<input required maxLength={200} value={draft.description} onChange={e => set({ description: e.target.value })}/></label>
      <fieldset className="memory-types"><legend>{zh ? '种类' : 'Kind'}</legend>{types.map(type => <label key={type} className={draft.type === type ? 'selected' : ''}><input type="radio" name={`${id}-type`} checked={draft.type === type} onChange={() => set({ type })}/>{typeLabel(type, zh)}</label>)}</fieldset>
      <label className="memory-field">{zh ? '内容' : 'Content'}<textarea required rows={8} value={draft.body} onChange={e => set({ body: e.target.value })}/></label>
      {error && <p className="skill-dialog-error" role="alert">{error}</p>}
      <footer><button type="button" className="skill-secondary" disabled={busy} onClick={close}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className="skill-primary" disabled={busy}>{busy ? (zh ? '正在保存…' : 'Saving…') : (zh ? '保存' : 'Save')}</button></footer>
    </form>
  </dialog>, document.body)
}

const importRuntimes = ['claude-code', 'codex', 'grok'] as const

function MemoryImportDialog({ zh, close, done }: { zh: boolean; close: () => void; done: (names: string[]) => void }) {
  const dialog = useRef<HTMLDialogElement>(null), id = useId()
  const [candidates, setCandidates] = useState<MemoryCandidate[]>(), [runtime, setRuntime] = useState<string>('claude-code')
  const [chosen, setChosen] = useState<Set<string>>(new Set()), [open, setOpen] = useState<string>()
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  useEffect(() => { const node = dialog.current; if (node && !node.open) node.showModal?.() }, [])
  useEffect(() => { memoryApi.candidates().then(value => setCandidates(value.candidates)).catch(e => setError((e as Error).message)) }, [])
  const list = (candidates || []).filter(c => c.runtime === runtime)
  const groups = [...new Set(list.map(c => c.group))]
  const toggle = (ids: string[], on: boolean) => setChosen(prev => { const next = new Set(prev); ids.forEach(v => on ? next.add(v) : next.delete(v)); return next })
  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true); setError('')
    try {
      const value = await memoryApi.importIDs([...chosen])
      if (value.failed?.length) setError(value.failed.join('\n'))
      else done(value.imported)
    } catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  return createPortal(<dialog ref={dialog} className="skill-import-dialog memory-import" aria-labelledby={`${id}-title`} onCancel={event => { event.preventDefault(); if (!busy) close() }} onKeyDown={event => event.stopPropagation()}>
    <form onSubmit={event => void submit(event)}>
      <header><h2 id={`${id}-title`}>{zh ? '导入旧记忆' : 'Import memories'}</h2><button type="button" className="skill-dialog-close" aria-label={zh ? '关闭' : 'Close'} disabled={busy} onClick={close}><X size={18}/></button></header>
      <p>{zh ? '勾选要带进 Milo 的条目，只导入一次，之后两边不同步。里面可能有测试或一次性任务的内容，挑真正长期有用的。DeepSeek 没有自带记忆。' : 'Pick entries to bring into Milo. This is a one-time copy; the two are not kept in sync. DeepSeek has no built-in memory.'}</p>
      <div className="task-skill-filters memory-runtime-tabs" role="group" aria-label={zh ? '来源运行时' : 'Source runtime'}>{importRuntimes.map(value => <button key={value} type="button" aria-pressed={runtime === value} onClick={() => setRuntime(value)}>{runtimeLabel(value)}<small>{(candidates || []).filter(c => c.runtime === value && !c.imported).length}</small></button>)}</div>
      <div className="memory-candidates">
        {!candidates && !error ? <p role="status">{zh ? '正在查找…' : 'Looking…'}</p>
          : !list.length ? <p className="task-skill-empty">{zh ? `${runtimeLabel(runtime)} 里没有可导入的记忆。` : `No memories found in ${runtimeLabel(runtime)}.`}</p>
          : groups.map(group => {
            const items = list.filter(c => c.group === group), open_ = items.filter(c => !c.imported).map(c => c.id)
            const all = open_.length > 0 && open_.every(v => chosen.has(v))
            return <fieldset key={group} className="memory-candidate-group">
              <legend><label><input type="checkbox" checked={all} disabled={!open_.length} onChange={e => toggle(open_, e.target.checked)}/><span title={group}>{group}</span><small>{items.length}</small></label></legend>
              {items.map(c => <div key={c.id} className="memory-candidate">
                <label><input type="checkbox" checked={c.imported || chosen.has(c.id)} disabled={c.imported} onChange={e => toggle([c.id], e.target.checked)}/><span><strong>{c.name}</strong>{c.imported && <em>{zh ? '已导入' : 'Imported'}</em>}<small>{c.description}</small></span></label>
                <button type="button" className="memory-peek" aria-expanded={open === c.id} onClick={() => setOpen(open === c.id ? undefined : c.id)}>{open === c.id ? (zh ? '收起' : 'Hide') : (zh ? '看内容' : 'Preview')}</button>
                {open === c.id && <pre className="memory-candidate-body">{c.body}</pre>}
              </div>)}
            </fieldset>
          })}
      </div>
      {error && <p className="skill-dialog-error" role="alert">{error}</p>}
      <footer><button type="button" className="skill-secondary" disabled={busy} onClick={close}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className="skill-primary" disabled={busy || !chosen.size}>{busy ? (zh ? '正在导入…' : 'Importing…') : (zh ? `导入 ${chosen.size} 条` : `Import ${chosen.size}`)}</button></footer>
    </form>
  </dialog>, document.body)
}
