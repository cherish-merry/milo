import { useCallback, useEffect, useMemo, useState } from 'react'
import { AlertTriangle, Check, CircleAlert, CircleSlash, LoaderCircle, RefreshCw } from 'lucide-react'
import { request } from '../api'
import { relativeTime } from './TaskListRow'
import { MiloMark, initials } from '../ui/BrandIcons'
import { InferenceServiceDialog } from './InferenceService'
import './skill-sync.css'

// 插件 → 技能：同步到 Milo Cloud 的部分。只有卡片一种视图；连上 Milo Cloud 后，每张卡片底部右边多出同步状态和开关，
// 项目级技能按工作区单独成组；技能页顶部只有一条状态条（左边 Milo Cloud 连接或同步进度，右边「部分运行时能用」）。
// 本机已安装的技能默认同步，工作区里的技能在这个工作区第一次远程执行后开始同步；后台几秒检查一次，只上传变化的部分，
// 关闭开关即不同步。上传前先做风险检查：二进制文件、疑似凭据和含密钥的文件不上传；Milo Cloud 还会用模型审核新技能
// （reviewing），有风险的（rejected）不用于远程执行。记忆不在这里：它保存在 Milo Cloud 上，按登录用户隔离。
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

// useInferenceConfigured 判断是否连接了 Milo Cloud；没连接时不显示同步状态和开关。
function useInferenceConfigured() {
  const [configured, setConfigured] = useState<boolean>(), [available, setAvailable] = useState<boolean>()
  const load = useCallback((signal?: AbortSignal) => request<{ available?: boolean; connected?: boolean }>('/api/inference', { signal })
    .then(value => { if (!signal?.aborted) { setConfigured(!!value?.connected); setAvailable(value?.available !== false) } })
    .catch(() => { if (!signal?.aborted) setConfigured(false) }), [])
  useEffect(() => { const abort = new AbortController(); void load(abort.signal); return () => abort.abort() }, [load])
  return { configured, available, reload: () => void load() }
}

const baseName = (path: string) => path.replace(/[\\/]+$/, '').split(/[\\/]/).pop() || path

// userKey 是用户级技能在同步清单里的键，和后端 skillsync.Key 一致（按技能目录名）。
export const userKey = (id: string) => `skill||${id}`

export type SkillSyncState = ReturnType<typeof useSkillSyncState>

// useSkillSyncState 是技能页用的同步状态：连没连、同步清单、项目级分组、汇总数字，以及立即同步和开关。
export function useSkillSyncState(query: string, includeProject: boolean) {
  const inference = useInferenceConfigured(), configured = inference.configured
  const sync = useSkillSync(configured === true)
  const [running, setRunning] = useState(false), [actionError, setActionError] = useState('')
  const items = useMemo(() => sync.status?.items || [], [sync.status])
  const byKey = useMemo(() => new Map(items.map(item => [item.key, item])), [items])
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
  // 只有连上 Milo Cloud、服务端开放了同步时才显示同步状态和开关；连不上时只提示原因，不逐条报错。
  const state = sync.status?.state ?? (sync.status ? 'ready' : undefined)
  const showSync = configured === true && state === 'ready'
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
  const error = configured === true && (showSync || actionError) ? (actionError || (showSync ? sync.error || sync.status?.error || '' : '')) : ''
  return {
    configured, available: inference.available, reconnect: inference.reload, state, showSync, waiting, notice: sync.status?.notice, status: sync.status,
    items, byKey, projects, error, busy: running || !!sync.status?.syncing,
    synced: count('synced'), reviewing: count('reviewing'), excluded: count('excluded'), failed: count('failed') + count('rejected'),
    syncNow: () => void syncNow(), toggle: (item: SyncItem) => void toggle(item),
  }
}

// SkillStatusStrip：技能页顶部唯一一条状态条。左段是 Milo Cloud（没连接时一句话 +「连接」，连上后是同步进度 +「立即同步」，
// 连不上或没开放同步时说明原因），右段是「只有部分运行时能用」+ 一键改成通用；两段都没有内容时整条不显示。
export function SkillStatusStrip({ zh, sync, partial, aligning, align }: { zh: boolean; sync: SkillSyncState; partial: number; aligning: boolean; align: () => void }) {
  const [connecting, setConnecting] = useState(false)
  const total = sync.items.length
  const cloud = sync.configured === false && sync.available !== false ? 'connect' : sync.showSync ? 'ready' : sync.waiting ? 'waiting' : ''
  if (!cloud && !partial && !sync.error) return null
  return <>
    {(cloud || partial > 0) && <div className="skill-strip">
      {cloud === 'connect' && <div className="skill-strip-part is-cloud">
        <MiloMark size={28} />
        <p>{zh ? '连接 Milo Cloud 后，可以选择把技能同步到云端。' : 'Connect Milo Cloud to sync chosen skills to the cloud.'}</p>
        <button type="button" className="skill-strip-action" onClick={() => setConnecting(true)}>{zh ? '连接' : 'Connect'}</button>
      </div>}
      {cloud === 'ready' && <div className="skill-strip-part is-cloud">
        <SyncRing done={sync.synced} total={total} zh={zh} />
        <p role="status"><b>{zh ? '同步到 Milo Cloud' : 'Sync to Milo Cloud'}</b><span>{sync.status ? (zh ? `已同步 ${sync.synced} / ${total}` : `${sync.synced} of ${total} synced`) : (zh ? '正在检查…' : 'Checking…')}{sync.reviewing > 0 && (zh ? ` · 审核中 ${sync.reviewing}` : ` · ${sync.reviewing} in review`)}{sync.excluded > 0 && (zh ? ` · 已关闭 ${sync.excluded}` : ` · ${sync.excluded} off`)}{sync.failed > 0 && <em>{zh ? ` · ${sync.failed} 个有问题` : ` · ${sync.failed} with issues`}</em>}</span></p>
        <button type="button" className="skill-strip-action" onClick={sync.syncNow} disabled={sync.busy} aria-busy={sync.busy}>{sync.busy ? <LoaderCircle size={14} className="skill-sync-spin" aria-hidden="true" /> : <RefreshCw size={14} aria-hidden="true" />}{sync.busy ? (zh ? '同步中' : 'Syncing') : (zh ? '立即同步' : 'Sync now')}</button>
      </div>}
      {cloud === 'waiting' && <div className="skill-strip-part is-cloud" role="status">
        <MiloMark size={28} />
        <p>{sync.state === 'disabled' ? (zh ? 'Milo Cloud 没有开放技能同步，远程执行只用云端已有的技能。' : 'Milo Cloud does not accept skill sync right now; remote runs use the skills already in the cloud.') : (sync.notice || (zh ? '暂时连不上 Milo Cloud，连上后自动同步。' : 'Cannot reach Milo Cloud right now. Skills sync automatically once it is reachable.'))}</p>
        {sync.state === 'offline' && <button type="button" className="skill-strip-action" onClick={sync.syncNow} disabled={sync.busy} aria-busy={sync.busy}>{sync.busy ? <LoaderCircle size={14} className="skill-sync-spin" aria-hidden="true" /> : <RefreshCw size={14} aria-hidden="true" />}{sync.busy ? (zh ? '正在连接' : 'Connecting') : (zh ? '重新连接' : 'Reconnect')}</button>}
      </div>}
      {partial > 0 && <div className="skill-strip-part is-runtimes">
        <span className="skill-strip-warn" aria-hidden="true"><AlertTriangle size={16} /></span>
        <p>{zh ? `${partial} 个技能只有部分运行时能用` : `${partial} skills only work on some runtimes`}</p>
        <button type="button" className="skill-strip-action" disabled={aligning} onClick={align}><Check size={14} aria-hidden="true" />{zh ? '全部改成通用' : 'Make all universal'}</button>
      </div>}
    </div>}
    {sync.error && <p className="skill-sync-error" role="alert"><CircleAlert size={16} aria-hidden="true" /><span>{sync.error}</span></p>}
    {connecting && <InferenceServiceDialog zh={zh} close={() => setConnecting(false)} saved={() => { setConnecting(false); sync.reconnect() }} />}
  </>
}

// SyncControl：卡片底部右边的同步状态和开关；后台还没扫描到的技能只显示「未同步」，暂时没有开关。
export function SyncControl({ zh, name, item, toggle }: { zh: boolean; name: string; item?: SyncItem; toggle: (item: SyncItem) => void }) {
  if (!item) return <span className="skill-sync-control"><span className="skill-sync-badge" title={zh ? '还没有同步，后台检查到后会自动同步。' : 'Not synced yet; it syncs automatically once detected.'}><CircleSlash size={14} aria-hidden="true" />{zh ? '未同步' : 'Not synced'}</span></span>
  return <span className="skill-sync-control"><SyncBadge zh={zh} item={item} /><button type="button" role="switch" className="skill-sync-switch" aria-checked={item.state !== 'excluded'} aria-label={zh ? `同步 ${name}` : `Sync ${name}`} onClick={() => toggle(item)} /></span>
}

// ProjectSkillGroups：项目级技能（不在已安装列表里），连上 Milo Cloud 后按工作区单独成组，同样是卡片。
export function ProjectSkillGroups({ zh, sync }: { zh: boolean; sync: SkillSyncState }) {
  if (!sync.showSync) return null
  return <>{sync.projects.map(([workspace, rows]) => <section key={workspace} className="skill-sync-group" aria-label={`${zh ? '项目级' : 'Project'} ${baseName(workspace)}`}>
    <h3 title={workspace}><b>{zh ? '项目级' : 'Project'}</b><span>{baseName(workspace)}</span><small>{rows.length}</small></h3>
    <div className="task-flow-grid">{rows.map(item => <article key={item.key} className={`flow-library-card${item.state === 'excluded' ? ' is-sync-off' : ''}`}>
      <div className="flow-card-main" title={item.local_dir}><span className="skill-card-head"><span className="skill-glyph" aria-hidden="true">{initials(item.name)}</span><span className="skill-card-title"><h3>{item.name}</h3></span></span><p>{item.description || (zh ? '该技能没有填写说明。' : 'This skill has no description.')}</p></div>
      <div className="flow-card-actions"><SyncControl zh={zh} name={item.name} item={item} toggle={sync.toggle} /></div>
    </article>)}</div>
  </section>)}</>
}

// skippedNote 列出没有上传的文件和原因（过大、二进制、疑似凭据或密钥），这些文件只在本机使用。
function skippedNote(zh: boolean, item: SyncItem) {
  if (!item.skipped?.length) return ''
  const lines = item.skipped.map(file => `${file.path}：${file.reason}`)
  return (zh ? `这些文件没有上传，只在本机使用：\n` : `These files were not uploaded and stay on this computer:\n`) + lines.join('\n')
}

// 状态同时用图标、文字和颜色表达，不只靠颜色；卡片底部放不下长文字，细节（时间、跳过的文件、错误原因）放在悬停提示里。
function SyncBadge({ zh, item }: { zh: boolean; item: SyncItem }) {
  switch (item.state) {
    case 'synced': {
      const when = item.synced_at ? relativeTime(item.synced_at, zh) : ''
      const age = !when ? '' : when === '刚刚' || when === 'now' ? when : zh ? `${when}前` : `${when} ago`
      const skipped = skippedNote(zh, item)
      const exact = item.synced_at ? new Date(item.synced_at).toLocaleString(zh ? 'zh-CN' : 'en-US') : ''
      return <span className={`skill-sync-badge ${skipped ? 'warning' : 'synced'}`} title={[age && (zh ? `${age}同步` : `Synced ${age}`), exact, skipped].filter(Boolean).join('\n') || undefined}>{skipped ? <CircleAlert size={14} aria-hidden="true" /> : <Check size={14} aria-hidden="true" />}{zh ? '已同步' : 'Synced'}</span>
    }
    case 'reviewing': return <span className="skill-sync-badge" title={zh ? 'Milo Cloud 正在用模型审核这个技能，通过后才用于远程执行；审核用掉的 token 计入你的用量，不另外收费。' : 'Milo Cloud is reviewing this skill with a model; it is used in remote runs once approved. Review tokens show in your usage at no extra charge.'}><LoaderCircle size={14} className="skill-sync-spin" aria-hidden="true" />{zh ? '审核中' : 'In review'}</span>
    case 'rejected': return <span className="skill-sync-badge failed" title={[item.error, ...(item.issues || []).map(issue => `${issue.file ? `${issue.file}：` : ''}${issue.detail}`)].filter(Boolean).join('\n')}><CircleAlert size={14} aria-hidden="true" />{zh ? '有风险' : 'Risky'}</span>
    case 'failed': return <span className="skill-sync-badge failed" title={[item.error, skippedNote(zh, item)].filter(Boolean).join('\n')}><CircleAlert size={14} aria-hidden="true" />{zh ? '同步失败' : 'Failed'}</span>
    case 'excluded': return <span className="skill-sync-badge"><CircleSlash size={14} aria-hidden="true" />{zh ? '已关闭' : 'Off'}</span>
    default: return <span className="skill-sync-badge"><LoaderCircle size={14} className="skill-sync-spin" aria-hidden="true" />{zh ? '同步中' : 'Syncing'}</span>
  }
}

// 同步进度环：已同步 / 全部。
function SyncRing({ done, total, zh }: { done: number; total: number; zh: boolean }) {
  const ratio = total ? done / total : 0
  return <span className="skill-sync-ring" style={{ ['--p' as string]: `${Math.round(ratio * 100)}%` }} aria-hidden="true" title={zh ? `已同步 ${done} / ${total}` : `${done} of ${total} synced`}><span /></span>
}
