import { useEffect, useState } from 'react'
import { request } from '../api'
import { useConfirmation } from '../Confirmation'
import { MarkdownField } from '../MarkdownField'
import './prompt-settings.css'
export type PromptCatalog = { revision: number; prompts: Record<string, string> }
// 按 Milo 与 Agent 交互的阶段列出全部 Prompt；未登记的键归入「其他」，不会被隐藏。
const promptUsage: Record<string, { group: PromptGroup; label: string; stage: string }> = {
  agent_language: { group: '系统提示', label: '应用语言', stage: '每轮随系统提示词注入；界面语言为中文或英文时生效' },
  agent_skills: { group: '系统提示', label: '技能与授权边界', stage: '每轮随系统提示词注入' },
  agent_progress: { group: '系统提示', label: '过程说明', stage: '任务轮次随系统提示词注入，要求执行中输出阶段性说明' },
  agent_remote_env: { group: '系统提示', label: '远程执行环境', stage: '任务工作目录在其他设备、经工具桥执行时注入' },
  task_outputs: { group: '会话启动', label: '交付规则', stage: '新会话或交付规则版本变化时放在消息最前面' },
  task_contract: { group: '会话启动', label: '任务执行契约', stage: '新会话首轮注入；包含语言、计划、沟通和执行边界' },
  task_reference: { group: '会话启动', label: '参考 Flow', stage: '新会话首轮且任务关联了 Flow 时，插入契约的「当前请求」之前' },
  task_resume: { group: '续聊', label: '本轮任务状态', stage: '续聊每轮放在用户消息之前' },
  task_plan_proposed: { group: '续聊', label: '计划待确认', stage: '续聊时计划处于待确认状态' },
  task_plan_blocked: { group: '续聊', label: '成果等待用户', stage: '续聊时有成果受阻或失败' },
  task_plan_ready: { group: '续聊', label: '计划未在执行', stage: '续聊时计划已确认但还有未完成成果' },
  task_plan_checking: { group: '续聊', label: '交付检查未完成', stage: '续聊时成果已完成、还有交付检查' },
  task_step_node: { group: '成果调度', label: '执行单个成果', stage: 'Milo 调度一个成果节点时发送' },
  task_step_nodes: { group: '成果调度', label: '执行多个成果', stage: 'Milo 一次调度多个无依赖成果时发送' },
  task_step_checks: { group: '成果调度', label: '执行交付检查', stage: '全部成果完成后调度 Agent 负责的检查' },
  connectors: { group: '附加说明', label: '已连接的平台', stage: '有已连接平台时放在消息前面' },
  connector_lark: { group: '附加说明', label: '飞书连接', stage: '已连接飞书时作为「已连接的平台」的一项' },
  automation_run: { group: '附加说明', label: '自动化运行', stage: '自动化定时运行时附在消息前（中文）' },
  automation_run_missed: { group: '附加说明', label: '自动化补跑', stage: '自动化错过计划时间后补跑时追加（中文）' },
  automation_run_quiet: { group: '附加说明', label: '自动化无更新标记', stage: '自动化开启「无更新不提醒」时追加（中文）' },
  automation_run_en: { group: '附加说明', label: '自动化运行 · 英文', stage: '英文界面下自动化定时运行时附在消息前' },
  automation_run_missed_en: { group: '附加说明', label: '自动化补跑 · 英文', stage: '英文界面下自动化补跑时追加' },
  automation_run_quiet_en: { group: '附加说明', label: '自动化无更新标记 · 英文', stage: '英文界面下开启「无更新不提醒」时追加' },
  chat_files: { group: '附加说明', label: '消息附件', stage: '用户随消息上传文件时追加（中文）' },
  chat_files_en: { group: '附加说明', label: '消息附件 · 英文', stage: '英文界面下用户随消息上传文件时追加' },
  images_omitted: { group: '附加说明', label: '图片超出上限', stage: '待发送图片超过单轮上限、部分未发送时追加' },
}
const promptGroups = ['系统提示', '会话启动', '续聊', '成果调度', '附加说明', '其他'] as const
type PromptGroup = typeof promptGroups[number]
const groupOf = (key: string): PromptGroup => promptUsage[key]?.group ?? '其他'
const usageKeys = Object.keys(promptUsage)
const order = (key: string) => { const index = usageKeys.indexOf(key); return index < 0 ? usageKeys.length : index }
const placeholdersOf = (text: string) => [...new Set(Array.from(text.matchAll(/\{\{([^{}\s]+)\}\}/g), match => match[1]))]
export function PromptSettings({ onDirty }: { onDirty: (dirty: boolean) => void }) {
  const { confirm, confirmation } = useConfirmation()
  const [catalog, setCatalog] = useState<PromptCatalog | null>(null), [defaults, setDefaults] = useState<PromptCatalog | null>(null)
  const [draft, setDraft] = useState<Record<string, string>>({}), [selected, setSelected] = useState('task_contract')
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
  const required = placeholdersOf(defaults?.prompts[selected] ?? '')
  return <section className="prompt-settings"><h2>Prompt · Debug</h2>
    {error && <p role="alert">{error}</p>}{notice && <p role="status">{notice}</p>}
    {!catalog ? <p>正在读取；Debug 关闭时不可编辑。</p> : <>
      <label>Prompt<select aria-label="Prompt" value={selected} disabled={busy} onChange={e => setSelected(e.target.value)}>{promptGroups.map(group => { const keys = Object.keys(draft).filter(key => groupOf(key) === group).sort((a, b) => order(a) - order(b)); return keys.length > 0 && <optgroup key={group} label={group}>{keys.map(key => <option key={key} value={key}>{promptUsage[key]?.label ?? key} · {key}</option>)}</optgroup> })}</select></label>
      {usage && <p className="prompt-usage"><strong>{usage.label}</strong><span>{usage.stage}</span></p>}
      {required.length > 0 && <p className="prompt-placeholders">必须保留的占位符：{required.map(name => <code key={name}>{`{{${name}}}`}</code>)}</p>}
      <div className="prompt-meta">{Array.from(draft[selected] || '').length} 字符 · 修订 {catalog.revision}{dirty ? ' · 未保存' : ''}</div>
      <MarkdownField key={selected} label="Prompt Markdown" disabled={busy} value={draft[selected] || ''} onChange={value => { setDraft(current => ({ ...current, [selected]: value })); setNotice('') }} />
      <div className="prompt-actions"><button disabled={busy || !dirty} onClick={save}>保存全部修改</button><button disabled={busy || !defaults} onClick={() => { if (defaults) { setDraft({ ...draft, [selected]: defaults.prompts[selected] }); setNotice('已恢复当前 Prompt 的内置草稿；保存后生效。') } }}>恢复当前默认</button><button disabled={busy} onClick={reload}>重新载入</button></div>
    </>}{confirmation}
  </section>
}
