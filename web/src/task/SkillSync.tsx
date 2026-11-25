import { useCallback, useEffect, useMemo, useState } from 'react'
import { Check, CircleAlert, CircleSlash, LoaderCircle, RefreshCw } from 'lucide-react'
import { request, type InstalledSkill } from '../api'
import { relativeTime } from './TaskListRow'
import './skill-sync.css'

// 插件 → 技能 → 本地的列表视图：逐行列出已安装的技能；连接了推理服务时，每行还显示同步状态和开关。
// 本机已安装的技能（Claude Code、通用、Codex 的技能目录）默认同步到推理服务，工作区里的技能在这个工作区
// 第一次远程执行后开始同步；
// 后台几秒检查一次，只上传变化的部分，关闭开关即不同步。上传前先做风险检查：二进制文件、疑似凭据和含密钥的文件
// 不上传；推理服务还会用模型审核新技能（reviewing），有风险的（rejected）不用于远程执行。
// 记忆不在这里：它保存在推理服务上，按登录用户隔离。
type Skipped = { path: string; reason: string }
type Issue = { file?: string; category?: string; detail: string }
export type SyncItem = { key: string; kind: 'skill'; source: 'user' | 'project'; workspace?: string; dir: string; name: string; description?: string; local_dir: string; files: number; state: 'synced' | 'pending' | 'reviewing' | 'rejected' | 'failed' | 'excluded'; synced_at?: string; error?: string; skipped?: Skipped[]; issues?: Issue[] }
// state：unconfigured 没设置推理服务，offline 连不上，disabled 推理服务没开放同步，ready 可以同步（同步地址由推理服务下发）。
export type SyncStatus = { configured: boolean; state?: 'unconfigured' | 'offline' | 'disabled' | 'ready'; notice?: string; syncing: boolean; checked_at?: string; error?: string; skills_dir: string; items: SyncItem[] }

const POLL_MS = 3000

function useSkillSync(enabled: boolean) {
  const [status, setStatus] = useState<SyncStatus>()
  const [error, setError] = useState('')
  const load = useCallback(async (signal?: AbortSignal) => {
    try { const value = await request<SyncStatus>('/api/inference/sync', { signal }); if (!signal?.aborted) { setStatus(value); setError('') } }
    catch (e) { if (!signal?.aborted) setError((e as Error).message) }
  }, [])
  useEffect(() => {
    if (!enabled) return
    const abort = new AbortController()
    void load(abort.signal)
    const timer = window.setInterval(() => void load(abort.signal), POLL_MS)
    return () => { abort.abort(); window.clearInterval(timer) }
  }, [enabled, load])
  return { status, error, setStatus, reload: load }
}

// useInferenceConfigured 判断是否连接了推理服务；没连接时列表视图不显示同步状态。
function useInferenceConfigured() {
  const [configured, setConfigured] = useState<boolean>()
  useEffect(() => {
    const abort = new AbortController()
    request<{ url?: string; has_token?: boolean }>('/api/inference', { signal: abort.signal })
      .then(value => { if (!abort.signal.aborted) setConfigured(!!value?.url && !!value?.has_token) })
      .catch(() => { if (!abort.signal.aborted) setConfigured(false) })
    return () => abort.abort()
  }, [])
  return configured
}

const baseName = (path: string) => path.replace(/[\\/]+$/, '').split(/[\\/]/).pop() || path

// userKey 是用户级技能在同步清单里的键，和后端 skillsync.Key 一致（按技能目录名）。
const userKey = (id: string) => `skill||${id}`

export function SkillListView({ zh, skills, query, includeProject, open }: { zh: boolean; skills: InstalledSkill[]; query: string; includeProject: boolean; open: (skill: InstalledSkill) => void }) {
  const configured = useInferenceConfigured()
  const sync = useSkillSync(configured === true)
  const [running, setRunning] = useState(false), [actionError, setActionError] = useState('')
  const items = useMemo(() => sync.status?.items || [], [sync.status])
  const byKey = useMemo(() => new Map(items.map(item => [item.key, item])), [items])
  // 项目级技能不在已安装列表里，按工作区分组列在后面。
  const projects = useMemo(() => {
    if (!includeProject) return []
    const q = query.trim().toLowerCase(), groups = new Map<string, SyncItem[]>()
    for (const item of items) {
      if (item.source !== 'project' || !item.workspace || q && !`${item.name} ${item.dir} ${item.description || ''}`.toLowerCase().includes(q)) continue
      groups.set(item.workspace, [...(groups.get(item.workspace) || []), item])
    }
    return [...groups.entries()].sort(([a], [b]) => baseName(a).localeCompare(baseName(b)))
  }, [items, query, includeProject])
  const count = (state: SyncItem['state']) => items.filter(item => item.state === state).length
  const synced = count('synced'), failed = count('failed') + count('rejected'), excluded = count('excluded'), reviewing = count('reviewing')
  const busy = running || !!sync.status?.syncing
  // 只有连上推理服务、服务端开放了同步时才显示每个技能的同步状态；连不上时只提示原因，不逐条报错。
  const state = sync.status?.state ?? (sync.status ? 'ready' : undefined)
  const connected = configured === true && state === 'ready'
  const showSync = connected
  const waiting = configured === true && (state === 'offline' || state === 'disabled')

  async function syncNow() {
    setRunning(true); setActionError('')
    try { sync.setStatus(await request<SyncStatus>('/api/inference/sync', { method: 'POST' })) }
    catch (e) { setActionError((e as Error).message) }
    finally { setRunning(false) }
  }
  async function toggle(item: SyncItem) {
    const off = item.state !== 'excluded'
    setActionError('')
    // 先在界面上切换，失败再以服务端为准。
    sync.setStatus(current => current && { ...current, items: current.items.map(row => row.key === item.key ? { ...row, state: off ? 'excluded' : 'pending' } : row) })
    try { sync.setStatus(await request<SyncStatus>('/api/inference/sync/excluded', { method: 'PUT', body: JSON.stringify({ key: item.key, excluded: off }) })) }
    catch (e) { setActionError((e as Error).message); void sync.reload() }
  }

  const shownError = configured === true && (showSync || actionError) ? (actionError || (showSync ? sync.error || sync.status?.error || '' : '')) : ''
  return <div className={`skill-sync${showSync ? ' with-sync' : ''}`}>
    {showSync && <div className="skill-sync-overview">
      <div className="skill-sync-overview-text">
        <h2>{zh ? '同步到推理服务' : 'Sync to the inference service'}</h2>
        <p>{zh ? '远程执行时使用这些技能，修改后自动同步。' : 'Used in remote runs and synced automatically when they change.'}</p>
      </div>
      <div className="skill-sync-overview-actions">
        <span className="skill-sync-summary" role="status">{sync.status ? (zh ? `已同步 ${synced} / ${items.length} 个` : `${synced} of ${items.length} synced`) : (zh ? '正在检查…' : 'Checking…')}{reviewing > 0 && (zh ? ` · 审核中 ${reviewing} 个` : ` · ${reviewing} in review`)}{excluded > 0 && (zh ? ` · 已关闭 ${excluded} 个` : ` · ${excluded} off`)}{failed > 0 && <span className="skill-sync-failed">{zh ? ` · ${failed} 个有问题` : ` · ${failed} with problems`}</span>}</span>
        <button type="button" className="skill-sync-now" onClick={() => void syncNow()} disabled={busy} aria-busy={busy}>{busy ? <LoaderCircle size={16} className="skill-sync-spin" aria-hidden="true" /> : <RefreshCw size={16} aria-hidden="true" />}{busy ? (zh ? '同步中' : 'Syncing') : (zh ? '立即同步' : 'Sync now')}</button>
      </div>
    </div>}
    {waiting && <div className="skill-sync-overview" role="status">
      <div className="skill-sync-overview-text">
        <h2>{zh ? '同步到推理服务' : 'Sync to the inference service'}</h2>
        <p>{state === 'disabled' ? (zh ? '这个推理服务没有开放技能同步，远程执行只用服务器上已有的技能。' : 'This inference service does not accept skill sync; remote runs use the skills already on its servers.') : (sync.status?.notice || (zh ? '暂时连不上 Milo 推理服务，连上后自动同步。' : 'Cannot reach the Milo inference service right now. Skills sync automatically once it is reachable.'))}</p>
      </div>
      {state === 'offline' && <div className="skill-sync-overview-actions"><button type="button" className="skill-sync-now" onClick={() => void syncNow()} disabled={busy} aria-busy={busy}>{busy ? <LoaderCircle size={16} className="skill-sync-spin" aria-hidden="true" /> : <RefreshCw size={16} aria-hidden="true" />}{busy ? (zh ? '正在连接' : 'Connecting') : (zh ? '重新连接' : 'Reconnect')}</button></div>}
    </div>}
    {configured === false && <p className="skill-sync-note">{zh ? '连接推理服务后（设置 → 推理服务），可以在这里选择把哪些技能同步到推理服务器，供远程执行使用。' : 'After connecting an inference service (Settings → Inference service), choose here which skills sync to its servers for remote runs.'}</p>}
    {shownError && <p className="skill-sync-error" role="alert"><CircleAlert size={16} aria-hidden="true" /><span>{shownError}</span></p>}
    <ul className="skill-sync-rows" aria-label={zh ? '已安装的技能' : 'Installed skills'}>{skills.map(skill => {
      const item = byKey.get(userKey(skill.id))
      return <li key={`${skill.source}/${skill.id}`} className={item?.state === 'excluded' ? 'excluded' : undefined}>
        <button type="button" className="skill-sync-main" onClick={() => open(skill)} aria-label={`${zh ? '查看技能' : 'View skill'} · ${skill.name}`}><b>{skill.name}</b><span>{skill.description || (zh ? '该技能没有填写说明。' : 'This skill has no description.')}</span></button>
        {showSync && (item ? <><SyncBadge zh={zh} item={item} /><SyncSwitch zh={zh} item={item} toggle={() => void toggle(item)} /></>
          : <><span className="skill-sync-badge" title={zh ? '还没有同步，后台检查到后会自动同步。' : 'Not synced yet; it syncs automatically once detected.'}><CircleSlash size={14} aria-hidden="true" />{zh ? '未同步' : 'Not synced'}</span><span className="skill-sync-switch-slot" aria-hidden="true" /></>)}
      </li>
    })}</ul>
    {showSync && projects.map(([workspace, rows]) => <section key={workspace} className="skill-sync-group" aria-label={`${zh ? '项目级' : 'Project'} ${baseName(workspace)}`}>
      <h3 title={workspace}><b>{zh ? '项目级' : 'Project'}</b><span>{baseName(workspace)}</span><small>{rows.length}</small></h3>
      <ul className="skill-sync-rows">{rows.map(item => <li key={item.key} className={item.state === 'excluded' ? 'excluded' : undefined}>
        <div className="skill-sync-main" title={item.local_dir}><b>{item.name}</b><span>{item.description || (zh ? '该技能没有填写说明。' : 'This skill has no description.')}</span></div>
        <SyncBadge zh={zh} item={item} />
        <SyncSwitch zh={zh} item={item} toggle={() => void toggle(item)} />
      </li>)}</ul>
    </section>)}
  </div>
}

function SyncSwitch({ zh, item, toggle }: { zh: boolean; item: SyncItem; toggle: () => void }) {
  return <button type="button" role="switch" className="skill-sync-switch" aria-checked={item.state !== 'excluded'} aria-label={zh ? `同步 ${item.name}` : `Sync ${item.name}`} onClick={toggle} />
}

// skippedNote 列出没有上传的文件和原因（过大、二进制、疑似凭据或密钥），这些文件只在本机使用。
function skippedNote(zh: boolean, item: SyncItem) {
  if (!item.skipped?.length) return ''
  const lines = item.skipped.map(file => `${file.path}：${file.reason}`)
  return (zh ? `这些文件没有上传，只在本机使用：\n` : `These files were not uploaded and stay on this computer:\n`) + lines.join('\n')
}

// 状态同时用图标、文字和颜色表达，不只靠颜色。
function SyncBadge({ zh, item }: { zh: boolean; item: SyncItem }) {
  switch (item.state) {
    case 'synced': {
      const when = item.synced_at ? relativeTime(item.synced_at, zh) : ''
      const age = !when ? '' : when === '刚刚' || when === 'now' ? when : zh ? `${when}前` : `${when} ago`
      const skipped = skippedNote(zh, item)
      const exact = item.synced_at ? new Date(item.synced_at).toLocaleString(zh ? 'zh-CN' : 'en-US') : ''
      return <span className={`skill-sync-badge ${skipped ? 'warning' : 'synced'}`} title={[exact, skipped].filter(Boolean).join('\n') || undefined}>{skipped ? <CircleAlert size={14} aria-hidden="true" /> : <Check size={14} aria-hidden="true" />}{zh ? '已同步' : 'Synced'}{age && <small>{age}</small>}{skipped && <small>{zh ? `跳过 ${item.skipped!.length} 个文件` : `${item.skipped!.length} skipped`}</small>}</span>
    }
    case 'reviewing': return <span className="skill-sync-badge" title={zh ? '推理服务正在用模型审核这个技能，通过后才用于远程执行；审核用掉的 token 算在你的用量里。' : 'The inference service is reviewing this skill with a model; it is used in remote runs once approved. The review tokens count toward your usage.'}><LoaderCircle size={14} className="skill-sync-spin" aria-hidden="true" />{zh ? '审核中' : 'In review'}</span>
    case 'rejected': return <span className="skill-sync-badge failed" title={[item.error, ...(item.issues || []).map(issue => `${issue.file ? `${issue.file}：` : ''}${issue.detail}`)].filter(Boolean).join('\n')}><CircleAlert size={14} aria-hidden="true" /><span>{zh ? '有风险：' : 'Risk: '}{item.error}</span></span>
    case 'failed': return <span className="skill-sync-badge failed" title={[item.error, skippedNote(zh, item)].filter(Boolean).join('\n')}><CircleAlert size={14} aria-hidden="true" /><span>{zh ? '未同步：' : 'Not synced: '}{item.error}</span></span>
    case 'excluded': return <span className="skill-sync-badge"><CircleSlash size={14} aria-hidden="true" />{zh ? '已关闭' : 'Off'}</span>
    default: return <span className="skill-sync-badge"><LoaderCircle size={14} className="skill-sync-spin" aria-hidden="true" />{zh ? '同步中' : 'Syncing'}</span>
  }
}
