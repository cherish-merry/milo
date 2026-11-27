import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { AlertTriangle, ArrowUpCircle, Check, CircleAlert, CircleSlash, FileLock2, LoaderCircle, RefreshCw, ShieldCheck, Undo2, X } from 'lucide-react'
import { request } from '../api'
import { relativeTime } from './TaskListRow'
import { MiloMark, initials } from '../ui/BrandIcons'
import { InferenceServiceDialog } from './InferenceService'
import './skill-sync.css'

// 插件 → 技能：同步到 Milo Cloud 的部分。只有卡片一种视图；连上 Milo Cloud 后，每张卡片底部右边多出同步状态和开关，
// 项目级技能按工作区单独成组；技能页顶部只有一条状态条（左边 Milo Cloud 连接或同步进度，右边「部分运行时能用」）。
// 技能默认不同步（Milo Cloud 会用模型审核上传的技能，自动同步会白白用掉用户的 token）：用户打开某个技能的开关时只上传这一个，
// 本机改过的技能显示「有更新」，点「同步」才上传；工作区里的技能在这个工作区第一次远程执行后出现在列表里。第一次上传前先展示
// 隐私说明（PrivacyDialog），同意后不再询问。上传前先做风险检查：二进制文件、疑似凭据和含密钥的文件不上传；Milo Cloud 还会用模型
// 审核新技能（reviewing），有风险的（rejected）不用于远程执行。记忆不在这里：它保存在 Milo Cloud 上，按登录用户隔离。
type Skipped = { path: string; reason: string }
type Issue = { file?: string; category?: string; detail: string }
export type SyncItem = { key: string; kind: 'skill'; source: 'user' | 'project'; workspace?: string; dir: string; name: string; description?: string; local_dir: string; files: number; state: 'synced' | 'pending' | 'outdated' | 'reviewing' | 'rejected' | 'failed' | 'excluded'; synced_at?: string; error?: string; skipped?: Skipped[]; issues?: Issue[] }
// state：unconfigured 没设置推理服务，offline 连不上，disabled 推理服务没开放同步，ready 可以同步（同步地址由推理服务下发）。
export type SyncStatus = { configured: boolean; state?: 'unconfigured' | 'offline' | 'disabled' | 'ready'; notice?: string; syncing: boolean; privacy_accepted?: boolean; checked_at?: string; error?: string; skills_dir: string; items: SyncItem[] }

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

// useSkillSyncState 是技能页用的同步状态：连没连、同步清单、项目级分组、汇总数字，以及同步更新和开关。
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
  // pending 是第一次同步前等用户同意隐私说明的动作：同意后接着做，取消就什么都不传。
  const [pending, setPending] = useState<() => Promise<void>>()
  const guarded = (action: () => Promise<void>) => {
    if (sync.status && !sync.status.privacy_accepted) { setPending(() => action); return }
    void action()
  }
  async function run(path: string, init: RequestInit) {
    setRunning(true); setActionError('')
    try { sync.setStatus(await request<SyncStatus>(path, init)) }
    catch (e) { setActionError((e as Error).message); void sync.reload() }
    finally { setRunning(false) }
  }
  const syncNow = () => guarded(() => run('/api/inference/sync', { method: 'POST' }))
  function toggle(item: SyncItem) {
    const on = item.state === 'excluded'
    const action = async () => {
      // 先在界面上切换，失败再以服务端为准。
      sync.setStatus(current => current && { ...current, items: current.items.map(row => row.key === item.key ? { ...row, state: on ? 'pending' : 'excluded' } : row) })
      await run('/api/inference/sync/included', { method: 'PUT', body: JSON.stringify({ key: item.key, included: on }) })
    }
    if (on) guarded(action); else void action()
  }
  async function acceptPrivacy() {
    const action = pending
    setActionError('')
    try { sync.setStatus(await request<SyncStatus>('/api/inference/sync/privacy', { method: 'POST' })) }
    catch (e) { setActionError((e as Error).message); return }
    setPending(undefined)
    await action?.()
  }
  const error = configured === true && (showSync || actionError) ? (actionError || (showSync ? sync.error || sync.status?.error || '' : '')) : ''
  return {
    configured, available: inference.available, reconnect: inference.reload, state, showSync, waiting, notice: sync.status?.notice, status: sync.status,
    items, byKey, projects, error, busy: running || !!sync.status?.syncing,
    synced: count('synced'), reviewing: count('reviewing'), excluded: count('excluded'), failed: count('failed') + count('rejected'),
    outdated: count('outdated') + count('pending'), chosen: items.length - count('excluded'),
    syncNow, toggle, retry: () => { setActionError(''); void sync.reload() },
    privacyAsked: !!pending, acceptPrivacy: () => void acceptPrivacy(), declinePrivacy: () => setPending(undefined),
  }
}

// SkillStatusStrip：技能页顶部唯一一条状态条。左段是 Milo Cloud（没连接时一句话 +「连接」，连上后是同步进度 +「同步更新」，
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
        <SyncRing done={sync.synced} total={sync.chosen} zh={zh} />
        <p role="status"><b>{zh ? '同步到 Milo Cloud' : 'Sync to Milo Cloud'}</b><span>{!sync.status ? (zh ? '正在检查…' : 'Checking…') : !sync.chosen ? (zh ? `技能默认不同步，打开开关同步需要的技能（共 ${total} 个）` : `Skills don’t sync by default. Turn on the ones you need (${total} total)`) : (zh ? `已选 ${sync.chosen} / ${total} · 已同步 ${sync.synced}` : `${sync.chosen} of ${total} chosen · ${sync.synced} synced`)}{sync.outdated > 0 && (zh ? ` · ${sync.outdated} 个有更新` : ` · ${sync.outdated} with updates`)}{sync.reviewing > 0 && (zh ? ` · 审核中 ${sync.reviewing}` : ` · ${sync.reviewing} in review`)}{sync.failed > 0 && <em>{zh ? ` · ${sync.failed} 个有问题` : ` · ${sync.failed} with issues`}</em>}</span></p>
        {sync.chosen > 0 && <button type="button" className="skill-strip-action" onClick={sync.syncNow} disabled={sync.busy || !sync.outdated} aria-busy={sync.busy} title={sync.outdated ? (zh ? '把选中技能在本机的改动上传到 Milo Cloud' : 'Upload local changes of the chosen skills') : (zh ? '选中的技能都是最新的' : 'Chosen skills are up to date')}>{sync.busy ? <LoaderCircle size={14} className="skill-sync-spin" aria-hidden="true" /> : <RefreshCw size={14} aria-hidden="true" />}{sync.busy ? (zh ? '同步中' : 'Syncing') : sync.outdated ? (zh ? `同步更新（${sync.outdated}）` : `Sync updates (${sync.outdated})`) : (zh ? '已是最新' : 'Up to date')}</button>}
      </div>}
      {cloud === 'waiting' && <div className="skill-strip-part is-cloud" role="status">
        <MiloMark size={28} />
        <p>{sync.state === 'disabled' ? (zh ? 'Milo Cloud 没有开放技能同步，远程执行只用云端已有的技能。' : 'Milo Cloud does not accept skill sync right now; remote runs use the skills already in the cloud.') : (sync.notice || (zh ? '暂时连不上 Milo Cloud，连上后可以继续同步。' : 'Cannot reach Milo Cloud right now. You can sync once it is reachable.'))}</p>
        {sync.state === 'offline' && <button type="button" className="skill-strip-action" onClick={sync.retry} disabled={sync.busy} aria-busy={sync.busy}>{sync.busy ? <LoaderCircle size={14} className="skill-sync-spin" aria-hidden="true" /> : <RefreshCw size={14} aria-hidden="true" />}{sync.busy ? (zh ? '正在连接' : 'Connecting') : (zh ? '重新连接' : 'Reconnect')}</button>}
      </div>}
      {partial > 0 && <div className="skill-strip-part is-runtimes">
        <span className="skill-strip-warn" aria-hidden="true"><AlertTriangle size={16} /></span>
        <p>{zh ? `${partial} 个技能只有部分运行时能用` : `${partial} skills only work on some runtimes`}</p>
        <button type="button" className="skill-strip-action" disabled={aligning} onClick={align}><Check size={14} aria-hidden="true" />{zh ? '全部改成通用' : 'Make all universal'}</button>
      </div>}
    </div>}
    {sync.error && <p className="skill-sync-error" role="alert"><CircleAlert size={16} aria-hidden="true" /><span>{sync.error}</span></p>}
    {sync.privacyAsked && <PrivacyDialog zh={zh} busy={sync.busy} error={sync.error} accept={sync.acceptPrivacy} close={sync.declinePrivacy} />}
    {connecting && <InferenceServiceDialog zh={zh} close={() => setConnecting(false)} saved={() => { setConnecting(false); sync.reconnect() }} />}
  </>
}

// SyncControl：卡片底部右边的同步状态和开关；后台还没扫描到的技能只显示「未同步」，暂时没有开关。开关默认关。
export function SyncControl({ zh, name, item, toggle }: { zh: boolean; name: string; item?: SyncItem; toggle: (item: SyncItem) => void }) {
  if (!item) return <span className="skill-sync-control"><span className="skill-sync-badge" title={zh ? '没有同步。检查到这个技能后可以打开开关同步。' : 'Not synced. You can turn on sync once it is detected.'}><CircleSlash size={14} aria-hidden="true" />{zh ? '未同步' : 'Not synced'}</span></span>
  return <span className="skill-sync-control"><SyncBadge zh={zh} item={item} /><button type="button" role="switch" className="skill-sync-switch" aria-checked={item.state !== 'excluded'} title={item.state === 'excluded' ? (zh ? '打开后只上传这一个技能' : 'Turn on to upload just this skill') : (zh ? '关闭后从 Milo Cloud 移除' : 'Turn off to remove it from Milo Cloud')} aria-label={zh ? `同步 ${name}` : `Sync ${name}`} onClick={() => toggle(item)} /></span>
}

// ProjectSkillGroups：项目级技能（不在已安装列表里），连上 Milo Cloud 后按工作区单独成组，同样是卡片。
export function ProjectSkillGroups({ zh, sync }: { zh: boolean; sync: SkillSyncState }) {
  if (!sync.showSync) return null
  return <>{sync.projects.map(([workspace, rows]) => <section key={workspace} className="skill-sync-group" aria-label={`${zh ? '项目级' : 'Project'} ${baseName(workspace)}`}>
    <h3 title={workspace}><b>{zh ? '项目级' : 'Project'}</b><span>{baseName(workspace)}</span><small>{rows.length}</small></h3>
    <div className="task-flow-grid">{rows.map(item => <article key={item.key} className="flow-library-card">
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
    case 'excluded': return <span className="skill-sync-badge"><CircleSlash size={14} aria-hidden="true" />{zh ? '未同步' : 'Not synced'}</span>
    case 'outdated': return <span className="skill-sync-badge warning" title={zh ? '本机改过，Milo Cloud 上还是旧版本；点顶部「同步更新」才上传。' : 'Changed on this computer; Milo Cloud still has the old version. Use “Sync updates” to upload.'}><ArrowUpCircle size={14} aria-hidden="true" />{zh ? '有更新' : 'Update'}</span>
    default: return <span className="skill-sync-badge" title={zh ? '还没上传；点顶部「同步更新」上传。' : 'Not uploaded yet; use “Sync updates”.'}><LoaderCircle size={14} className="skill-sync-spin" aria-hidden="true" />{zh ? '待同步' : 'Pending'}</span>
  }
}

// 同步进度环：已同步 / 全部。
function SyncRing({ done, total, zh }: { done: number; total: number; zh: boolean }) {
  const ratio = total ? done / total : 0
  return <span className="skill-sync-ring" style={{ ['--p' as string]: `${Math.round(ratio * 100)}%` }} aria-hidden="true" title={zh ? `已同步 ${done} / ${total}` : `${done} of ${total} synced`}><span /></span>
}

// PrivacyDialog：第一次同步前说明上传什么、不上传什么、Milo Cloud 怎么处理、怎么撤回；同意后才上传，之后不再询问。
function PrivacyDialog({ zh, busy, error, accept, close }: { zh: boolean; busy: boolean; error: string; accept: () => void; close: () => void }) {
  const id = useId(), dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null
    const element = dialog.current!
    element.showModal()
    return () => { element.close(); if (previous?.isConnected) previous.focus() }
  }, [])
  const facts = zh ? [
    [<ArrowUpCircle size={16} />, '只上传你选中的技能', '打开开关的技能才会上传：技能目录里的文件（SKILL.md、脚本、参考资料）和它在本机的路径。没打开的技能不会离开这台电脑。'],
    [<FileLock2 size={16} />, '敏感文件自动跳过', '二进制文件、过大的文件、疑似凭据（如 .env、密钥文件）和内容里有密钥的文件不上传，只在本机使用；跳过了哪些会在卡片上标出。'],
    [<ShieldCheck size={16} />, '按账号保存，先审核再使用', 'Milo Cloud 按你的账号单独保存，只用于你自己的远程任务。新上传或改过的技能会先用模型做安全审核，审核用掉的 token 计入你的用量；有风险的不会用于远程执行。'],
    [<Undo2 size={16} />, '不会自动同步，随时撤回', '本机改了技能不会自动上传，需要你点「同步更新」；关掉开关即从 Milo Cloud 移除。'],
  ] : [
    [<ArrowUpCircle size={16} />, 'Only skills you choose are uploaded', 'Only skills you turn on are uploaded: the files in the skill folder (SKILL.md, scripts, references) and its path on this computer. Others never leave this computer.'],
    [<FileLock2 size={16} />, 'Sensitive files are skipped', 'Binaries, oversized files, likely credentials (such as .env or key files) and files containing secrets stay on this computer; each card shows what was skipped.'],
    [<ShieldCheck size={16} />, 'Kept per account, reviewed before use', 'Milo Cloud keeps them under your account for your own remote runs only. New or changed skills are reviewed by a model first; those tokens count toward your usage. Risky skills are not used.'],
    [<Undo2 size={16} />, 'No automatic sync; undo anytime', 'Local edits are not uploaded until you choose “Sync updates”. Turn a skill off to remove it from Milo Cloud.'],
  ]
  return createPortal(<dialog ref={dialog} className="model-settings-dialog cloud-connect-dialog" aria-labelledby={`${id}-title`} aria-describedby={`${id}-description`} onCancel={event => { event.preventDefault(); if (!busy) close() }} onKeyDown={event => event.stopPropagation()}>
    <form onSubmit={event => { event.preventDefault(); accept() }}>
      <header className="cloud-connect-hero"><button type="button" className="model-dialog-close" aria-label={zh ? '关闭' : 'Close'} disabled={busy} onClick={close}><X size={20} /></button><MiloMark size={56} cloud /><h2 id={`${id}-title`}>{zh ? '同步技能前，请先了解' : 'Before syncing skills'}</h2><p className="cloud-connect-lead">{zh ? '同步后，远程执行的 Agent 才能用上这些技能。' : 'Synced skills become available to the agent in remote runs.'}</p></header>
      <ul id={`${id}-description`} className="cloud-connect-facts">{facts.map(([icon, title, detail]) => <li key={title as string}><span aria-hidden="true">{icon}</span><div><b>{title}</b><small>{detail}</small></div></li>)}</ul>
      {error && <p role="alert" className="model-settings-error">{error}</p>}
      <footer><button type="button" disabled={busy} onClick={close}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className="model-save" disabled={busy}>{busy ? (zh ? '正在同步…' : 'Syncing…') : (zh ? '同意并同步' : 'Agree and sync')}</button></footer>
    </form>
  </dialog>, document.body)
}
