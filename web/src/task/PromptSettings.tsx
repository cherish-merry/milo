import { useEffect, useState } from 'react'
import { request } from '../api'
import { useConfirmation } from '../Confirmation'
import { MarkdownField } from '../MarkdownField'
import './prompt-settings.css'
export type PromptCatalog = { revision: number; prompts: Record<string, string> }
// 按下发方式分组：会话级规则整个会话只给一次（系统提示或开发者说明），每轮事实随消息附带；未登记的键归入「其他」。
const promptUsage: Record<string, { group: PromptGroup; label: string; stage: string }> = {
  session_rules: { group: '会话级规则', label: '会话规则', stage: '每个任务会话开始时给一次（Claude 放进系统提示，Codex 作为开发者说明）：Agent 自己不知道的 Milo 约定——回复、计划与执行、成果、task.json、运行环境（Codex 任务多一段输出约定）' },
  task_reference: { group: '会话级规则', label: '参考 Flow', stage: '任务关联了 Flow 时与会话规则一起给出；会话中途挂上或更换时在那一轮补发一次' },
  connector_lark: { group: '会话级规则', label: '飞书连接', stage: '已连接飞书时与会话规则一起给出；会话中途连接或账号变化时补发一次' },
  agent_remote_env: { group: '会话级规则', label: '远程执行环境', stage: '任务工作目录在其他设备、经工具桥执行时追加在系统提示末尾' },
  flow_authoring: { group: '每轮事实', label: '沉淀为 Flow', stage: '用户点「沉淀为 Flow」时附在那条消息前：指导 Agent 从下次使用者的角度回顾本次任务、写环节和使用说明，把草稿写进任务目录的 flow-draft.json' },
  turn_notes: { group: '每轮事实', label: '每轮附注', stage: '随消息附带的事实，各段按需出现：计划有变化时的「本轮任务状态」、自动化运行说明、上传的附件、超出上限没发送的图片' },
}
const promptGroups = ['会话级规则', '每轮事实', '其他'] as const
type PromptGroup = typeof promptGroups[number]
const groupOf = (key: string): PromptGroup => promptUsage[key]?.group ?? '其他'
const usageKeys = Object.keys(promptUsage)
const order = (key: string) => { const index = usageKeys.indexOf(key); return index < 0 ? usageKeys.length : index }
const placeholdersOf = (text: string) => [...new Set(Array.from(text.matchAll(/\{\{([^{}\s#/]+)\}\}/g), match => match[1]))]
// 可选段落 {{#name}}…{{/name}} 由 Milo 按条件保留或去掉，标记必须原样保留。
const sectionsOf = (text: string) => [...new Set(Array.from(text.matchAll(/\{\{#([^{}\s]+)\}\}/g), match => match[1]))]
export function PromptSettings({ onDirty }: { onDirty: (dirty: boolean) => void }) {
  const { confirm, confirmation } = useConfirmation()
  const [catalog, setCatalog] = useState<PromptCatalog | null>(null), [defaults, setDefaults] = useState<PromptCatalog | null>(null)
  const [draft, setDraft] = useState<Record<string, string>>({}), [selected, setSelected] = useState('session_rules')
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
  const usage = promptUsage[selected]
  const required = placeholdersOf(defaults?.prompts[selected] ?? ''), sections = sectionsOf(defaults?.prompts[selected] ?? '')
  const modified = (key: string) => !!defaults && defaults.prompts[key] !== undefined && draft[key] !== defaults.prompts[key]
  return <section className="prompt-settings"><h2>Prompt · Debug</h2>
    {error && <p role="alert">{error}</p>}{notice && <p role="status">{notice}</p>}
    {!catalog ? <p>正在读取；Debug 关闭时不可编辑。</p> : <>
      <label>Prompt<select aria-label="Prompt" value={selected} disabled={busy} onChange={e => setSelected(e.target.value)}>{promptGroups.map(group => { const keys = Object.keys(draft).filter(key => groupOf(key) === group).sort((a, b) => order(a) - order(b)); return keys.length > 0 && <optgroup key={group} label={group}>{keys.map(key => <option key={key} value={key}>{promptUsage[key]?.label ?? key} · {key}{modified(key) ? ' · 已修改' : ''}</option>)}</optgroup> })}</select></label>
      {usage && <p className="prompt-usage"><strong>{usage.label}</strong><span>{usage.stage}</span></p>}
      {required.length > 0 && <p className="prompt-placeholders">必须保留的占位符：{required.map(name => <code key={name}>{`{{${name}}}`}</code>)}</p>}
      {sections.length > 0 && <p className="prompt-placeholders">可选段落（按条件保留，标记须成对保留）：{sections.map(name => <code key={name}>{`{{#${name}}}…{{/${name}}}`}</code>)}</p>}
      <div className="prompt-meta">{Array.from(draft[selected] || '').length} 字符{modified(selected) ? ` · 已修改（内置 ${Array.from(defaults?.prompts[selected] || '').length} 字符）` : ' · 内置版本'} · 修订 {catalog.revision}{dirty ? ' · 未保存' : ''}</div>
      <MarkdownField key={selected} label="Prompt Markdown" disabled={busy} value={draft[selected] || ''} onChange={value => { setDraft(current => ({ ...current, [selected]: value })); setNotice('') }} />
      <div className="prompt-actions"><button disabled={busy || !dirty} onClick={save}>保存全部修改</button><button disabled={busy || !defaults} onClick={() => { if (defaults) { setDraft({ ...draft, [selected]: defaults.prompts[selected] }); setNotice('已恢复当前 Prompt 的内置草稿；保存后生效。') } }}>恢复当前默认</button><button disabled={busy} onClick={reload}>重新载入</button></div>
    </>}{confirmation}
  </section>
}
