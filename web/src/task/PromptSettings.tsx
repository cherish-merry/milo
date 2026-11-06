import { useEffect, useState } from 'react'
import { request } from '../api'
import { useConfirmation } from '../Confirmation'
import { MarkdownField } from '../MarkdownField'
import './prompt-settings.css'
export type PromptCatalog = { revision: number; prompts: Record<string, string> }
const promptUsage = {
  task_system: { group: '会话启动', label: '任务执行', stage: '新任务首次执行时注入；包含语言、计划、沟通和执行边界' },
  task_delivery: { group: '会话启动', label: '任务交付', stage: '新会话或交付规则版本变化时注入' },
} as const
type PromptKey = keyof typeof promptUsage
const promptGroups = ['会话启动'] as const
export function PromptSettings({ onDirty }: { onDirty: (dirty: boolean) => void }) {
  const { confirm, confirmation } = useConfirmation()
  const [catalog, setCatalog] = useState<PromptCatalog | null>(null), [defaults, setDefaults] = useState<PromptCatalog | null>(null)
  const [draft, setDraft] = useState<Record<string, string>>({}), [selected, setSelected] = useState('task_system')
  const [busy, setBusy] = useState(false), [error, setError] = useState(''), [notice, setNotice] = useState('')
  const dirty = !!catalog && JSON.stringify(draft) !== JSON.stringify(catalog.prompts)
  useEffect(() => { onDirty(dirty); return () => onDirty(false) }, [dirty, onDirty])
  useEffect(() => {
    const abort = new AbortController()
    Promise.all([request<PromptCatalog>('/api/debug/prompts', { signal: abort.signal }), request<PromptCatalog>('/api/debug/prompts/defaults', { signal: abort.signal })]).then(([current, builtins]) => { setCatalog(current); setDraft(current.prompts); setDefaults(builtins); setSelected(key => current.prompts[key] !== undefined ? key : Object.keys(current.prompts).sort()[0] || '') }).catch(e => { if (!abort.signal.aborted) setError(`无法读取 Prompt：${e.message}`) })
    return () => abort.abort()
  }, [])
  useEffect(() => { if (!dirty) return; const warn = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = '' }; window.addEventListener('beforeunload', warn); return () => window.removeEventListener('beforeunload', warn) }, [dirty])
  async function save() {
    if (!catalog) return
    setBusy(true); setError(''); setNotice('')
    try { const current = await request<PromptCatalog>('/api/debug/prompts', { method: 'PUT', body: JSON.stringify({ revision: catalog.revision, prompts: draft }) }); setCatalog(current); setDraft(current.prompts); setNotice('已保存；下次构建 Prompt 时生效，正在执行的请求不变。') }
    catch (e) { setError(`保存失败，草稿已保留。${e instanceof Error ? e.message : e}。如版本冲突，请复制草稿后重新载入。`) }
    finally { setBusy(false) }
  }
  async function reload() {
    if (dirty && !await confirm('丢弃未保存的 Prompt 修改并重新载入？')) return
    setBusy(true); setError('')
    try { const current = await request<PromptCatalog>('/api/debug/prompts'); setCatalog(current); setDraft(current.prompts); setNotice('已载入服务器最新版本。') }
    catch (e) { setError(`读取失败，草稿已保留：${e instanceof Error ? e.message : e}`) }
    finally { setBusy(false) }
  }
  const usage = promptUsage[selected as PromptKey]
  return <section className="prompt-settings"><h2>Prompt · Debug</h2>
    {error && <p role="alert">{error}</p>}{notice && <p role="status">{notice}</p>}
    {!catalog ? <p>正在读取；Debug 关闭时不可编辑。</p> : <>
      <label>Prompt<select aria-label="Prompt" value={selected} disabled={busy} onChange={e => setSelected(e.target.value)}>{promptGroups.map(group => <optgroup key={group} label={group}>{Object.keys(draft).filter(key => promptUsage[key as PromptKey]?.group === group).map(key => <option key={key} value={key}>{promptUsage[key as PromptKey].label} · {key}</option>)}</optgroup>)}</select></label>
      {usage && <p className="prompt-usage"><strong>{usage.label}</strong><span>{usage.stage}</span></p>}
      <div className="prompt-meta">{Array.from(draft[selected] || '').length} 字符 · 修订 {catalog.revision}{dirty ? ' · 未保存' : ''}</div>
      <MarkdownField key={selected} label="Prompt Markdown" disabled={busy} value={draft[selected] || ''} onChange={value => { setDraft(current => ({ ...current, [selected]: value })); setNotice('') }} />
      <div className="prompt-actions"><button disabled={busy || !dirty} onClick={save}>保存全部修改</button><button disabled={busy || !defaults} onClick={() => { if (defaults) { setDraft({ ...draft, [selected]: defaults.prompts[selected] }); setNotice('已恢复当前 Prompt 的内置草稿；保存后生效。') } }}>恢复当前默认</button><button disabled={busy} onClick={reload}>重新载入</button></div>
    </>}{confirmation}
  </section>
}
