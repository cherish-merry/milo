import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { ArrowLeft, CloudDownload, Download, LayoutGrid, List, Package, Search, Share2, Trash2, Upload, X } from 'lucide-react'
import { ApiError, deleteSkill, exportSkill, getFlowHubSkill, getSkill, importSkill, installFlowHubSkill, listFlowHubSkills, listSkills, publishFlowHubSkill, type FlowHubSkill, type InstalledSkill, type SkillTarget } from '../api'
import { useConfirmation } from '../Confirmation'
import { MarkdownPreview } from '../MarkdownField'
import { friendlyFlowHubError, missingRoute } from './flowhubErrors'
import { SkillListView } from './SkillSync'
import { savePreference } from './PanelResize'

const runtimeFilters = ['all', 'agents', 'claude-code', 'codex'] as const
type RuntimeFilter = typeof runtimeFilters[number]

// 技能由运行器 CLI 自己装载；这里展示已安装的技能，支持导入、导出和删除（删除进回收站），
// 也可以从 FlowHub（界面上叫「公开」）浏览、安装技能，或把本地技能发布到 FlowHub。
// 本地技能可以切换卡片和列表两种视图；连接了推理服务时，列表视图逐行管理哪些技能同步过去供远程执行使用。
export function SkillLibrary({ zh }: { zh: boolean }) {
  const [skills, setSkills] = useState<InstalledSkill[]>([]), [roots, setRoots] = useState<string[]>([])
  const [query, setQuery] = useState(''), [runtime, setRuntime] = useState<RuntimeFilter>('all')
  const [selected, setSelected] = useState<InstalledSkill>(), [detail, setDetail] = useState<InstalledSkill>()
  const [source, setSource] = useState<'local' | 'hub'>('local'), [hubSkills, setHubSkills] = useState<FlowHubSkill[]>([])
  const [view, setView] = useState<'grid' | 'list'>(() => { try { return localStorage.getItem('milo.skills.view') === 'list' ? 'list' : 'grid' } catch { return 'grid' } })
  const chooseView = (value: 'grid' | 'list') => { setView(value); savePreference('milo.skills.view', value) }
  const [remote, setRemote] = useState<FlowHubSkill>(), [remoteDetail, setRemoteDetail] = useState<FlowHubSkill>()
  const [loading, setLoading] = useState(true), [error, setError] = useState(''), [retry, setRetry] = useState(0)
  const [importing, setImporting] = useState(false), [busy, setBusy] = useState(false), [notice, setNotice] = useState('')
  const [installing, setInstalling] = useState<FlowHubSkill>(), [publishing, setPublishing] = useState<InstalledSkill>()
  const { confirm, confirmation } = useConfirmation()
  async function download(skill: InstalledSkill) {
    setBusy(true); setNotice('')
    try { saveBlob(await exportSkill(skill), `${skill.id}.zip`); setNotice(zh ? `已导出「${skill.name}」。` : `Exported “${skill.name}”.`) }
    catch (e) { setNotice((e as Error).message) } finally { setBusy(false) }
  }
  // 删除会移除 Milo 能看到的全部副本；实体目录进回收站，可手动恢复。
  async function remove(skill: InstalledSkill) {
    if (!await confirm(zh ? `删除技能「${skill.name}」？Claude Code 和 Codex 都将不再加载它，文件会移到 Milo 数据目录的回收站。` : `Delete “${skill.name}”? Claude Code and Codex will stop loading it. Its files move to the Milo data trash.`)) return
    setBusy(true); setNotice('')
    try { await deleteSkill(skill.id); setSelected(undefined); setRetry(n => n + 1); setNotice(zh ? `已删除「${skill.name}」。` : `Deleted “${skill.name}”.`) }
    catch (e) { setNotice((e as Error).message) } finally { setBusy(false) }
  }
  async function install(file: File, target: SkillTarget) {
    try { return await importSkill(file, target) }
    catch (e) {
      if (!(e instanceof ApiError) || e.status !== 409) throw e
      if (!await confirm(zh ? `${e.message}覆盖它吗？旧版本会移到 Milo 数据目录的回收站。` : `${e.message} Replace it? The old version moves to the Milo data trash.`)) return
      return importSkill(file, target, true)
    }
  }
  async function installHub(item: FlowHubSkill, target: SkillTarget) {
    const input = { namespace: item.namespace, name: item.name, version: item.version, target }
    try { return await installFlowHubSkill(input) }
    catch (e) {
      if (!(e instanceof ApiError) || e.status !== 409) throw e
      if (!await confirm(zh ? `${e.message}用 FlowHub 上的 ${item.version} 覆盖它吗？旧版本会移到 Milo 数据目录的回收站。` : `${e.message} Replace it with ${item.version} from FlowHub? The old version moves to the Milo data trash.`)) return
      return installFlowHubSkill({ ...input, overwrite: true })
    }
  }
  async function publish(skill: InstalledSkill, version: string) {
    setBusy(true); setNotice('')
    try {
      const pkg = await publishFlowHubSkill({ id: skill.id, source: skill.source, version })
      setPublishing(undefined); setSelected(undefined); setRetry(n => n + 1)
      setNotice(zh ? `已发布「${skill.name}」到 FlowHub：${pkg.namespace}/${pkg.name} ${pkg.version}。` : `Published “${skill.name}” to FlowHub as ${pkg.namespace}/${pkg.name} ${pkg.version}.`)
    } finally { setBusy(false) }
  }
  useEffect(() => {
    let current = true
    setLoading(true); setError(''); setDetail(undefined); setRemoteDetail(undefined)
    const hub = !selected && (!!remote || source === 'hub')
    const request: Promise<void> = selected ? getSkill(selected.id, selected.source).then(value => { if (current) setDetail(value) })
      : remote ? getFlowHubSkill(remote.namespace, remote.name, remote.version).then(value => { if (current) setRemoteDetail(value) })
      : source === 'hub' ? listFlowHubSkills(query).then(value => { if (current) setHubSkills(value) })
      : listSkills(query).then(value => { if (current) { setSkills(value.skills); setRoots(value.roots) } })
    void request.catch(e => { if (current) setError(skillError(e, zh, !selected && !remote, hub)) }).finally(() => { if (current) setLoading(false) })
    return () => { current = false }
  }, [selected, remote, source, query, retry, zh])
  const visible = skills.filter(skill => runtime === 'all' || runtimes(skill).includes(runtime))
  const chooseSource = (value: 'local' | 'hub') => { setSource(value); setSelected(undefined); setRemote(undefined); setNotice('') }
  return <section className="task-skill-library" aria-label={zh ? '技能' : 'Skills'}>
    {confirmation}
    {!selected && !remote && <div className="task-skill-toolbar"><div className="flow-source-tabs"><button className={source === 'local' ? 'active' : ''} aria-pressed={source === 'local'} onClick={() => chooseSource('local')}>{zh ? '本地' : 'Local'}</button><button className={source === 'hub' ? 'active' : ''} aria-pressed={source === 'hub'} onClick={() => chooseSource('hub')}>{zh ? '公开' : 'Public'}</button></div><div className="task-skill-search"><Search size={16} aria-hidden="true"/><input aria-label={zh ? '搜索技能' : 'Search skills'} value={query} onChange={event => setQuery(event.target.value)} placeholder={source === 'hub' ? (zh ? '搜索公开的技能' : 'Search public skills') : (zh ? '搜索技能' : 'Search skills')}/>{!!query && <button type="button" className="task-skill-clear" aria-label={zh ? '清除搜索' : 'Clear search'} onClick={() => setQuery('')}><X size={14}/></button>}</div>{source === 'local' && <button type="button" className="skill-import-button" onClick={() => { setNotice(''); setImporting(true) }}><Upload size={15}/>{zh ? '导入技能' : 'Import skill'}</button>}</div>}
    {notice && <p className="flow-hub-notice" role="status">{notice}</p>}
    {loading ? <p role="status">{zh ? '正在加载…' : 'Loading…'}</p>
      : error ? <div role="alert"><p>{error}</p><button onClick={() => setRetry(n => n + 1)}>{zh ? '重试' : 'Retry'}</button>{(selected || remote) && <button onClick={() => { setSelected(undefined); setRemote(undefined) }}>{zh ? '返回技能列表' : 'Back to skills'}</button>}</div>
      : detail ? <SkillDetail skill={detail} zh={zh} busy={busy} back={() => setSelected(undefined)} download={() => void download(detail)} publish={() => { setNotice(''); setPublishing(detail) }} remove={detail.builtin ? undefined : () => void remove(detail)}/>
      : remote && remoteDetail ? <HubSkillDetail item={remoteDetail} zh={zh} busy={busy} back={() => setRemote(undefined)} install={() => { setNotice(''); setInstalling(remoteDetail) }}/>
      : source === 'hub' ? <HubSkills items={hubSkills} query={query} zh={zh} busy={busy} open={setRemote} install={item => { setNotice(''); setInstalling(item) }}/>
      : skills.length ? <>
        <div className="task-skill-bar">
          <h2 className="task-skill-heading">{zh ? '已安装' : 'Installed'}<span>{visible.length}</span></h2>
          <div className="task-skill-bar-tools">
            <div className="task-skill-filters" role="group" aria-label={zh ? '按运行时筛选' : 'Filter by runtime'}>{runtimeFilters.map(value => <button key={value} type="button" aria-pressed={runtime === value} onClick={() => setRuntime(value)}>{filterLabel(value, zh)}<small>{value === 'all' ? skills.length : skills.filter(skill => runtimes(skill).includes(value)).length}</small></button>)}</div>
            <div className="task-skill-views" role="group" aria-label={zh ? '视图' : 'View'}><button type="button" aria-pressed={view === 'grid'} aria-label={zh ? '卡片视图' : 'Card view'} title={zh ? '卡片视图' : 'Card view'} onClick={() => chooseView('grid')}><LayoutGrid size={16} aria-hidden="true"/></button><button type="button" aria-pressed={view === 'list'} aria-label={zh ? '列表视图（管理同步到推理服务的技能）' : 'List view (manage skills synced to the inference service)'} title={zh ? '列表视图：管理同步到推理服务的技能' : 'List view: manage skills synced to the inference service'} onClick={() => chooseView('list')}><List size={16} aria-hidden="true"/></button></div>
          </div>
        </div>
        {visible.length && view === 'list' ? <SkillListView zh={zh} skills={visible} query={query} includeProject={runtime === 'all' || runtime === 'claude-code'} open={setSelected}/>
        : visible.length ? <div className="task-flow-grid">{visible.map(skill => <article className="flow-library-card" key={`${skill.source}/${skill.id}`}><button className="flow-card-main" onClick={() => setSelected(skill)} aria-label={`${zh ? '查看技能' : 'View skill'} · ${skill.name}`}><Package size={22}/><h3>{skill.name}</h3><p>{skill.description || (zh ? '该技能没有填写说明。' : 'This skill has no description.')}</p></button><div className="flow-card-actions"><button className="flow-card-action" disabled={busy} onClick={() => { setNotice(''); setPublishing(skill) }}><Share2 size={15}/>{zh ? '发布' : 'Publish'}</button><button className="flow-card-action" disabled={busy} onClick={() => void download(skill)}><Download size={15}/>{zh ? '导出' : 'Export'}</button>{!skill.builtin && <button className="flow-card-action" disabled={busy} onClick={() => void remove(skill)}><Trash2 size={15}/>{zh ? '删除' : 'Delete'}</button>}</div></article>)}</div>
          : <div className="task-skill-empty"><p>{zh ? `${filterLabel(runtime, zh)} 下没有已安装的技能。` : `No skills installed for ${filterLabel(runtime, zh)}.`}</p></div>}
      </>
      : <div className="task-skill-empty"><p>{query ? (zh ? '没有匹配的技能。' : 'No matching skills.') : (zh ? '本机还没有已安装的技能。可以点「导入技能」安装，或由运行器 CLI 自行安装。' : 'No skills installed on this machine. Use Import skill, or install them with the runner CLI.')}</p>{!query && !!roots.length && <ul>{roots.map(root => <li key={root}><code>{root}</code></li>)}</ul>}</div>}
    {importing && <SkillImportDialog zh={zh} close={() => setImporting(false)} install={install} done={skill => { setImporting(false); setQuery(''); setRetry(n => n + 1); setNotice(zh ? `已导入「${skill.name}」。` : `Imported “${skill.name}”.`) }}/>}
    {installing && <SkillTargetDialog zh={zh} title={zh ? `安装「${installing.title || installing.name}」` : `Install “${installing.title || installing.name}”`} hint={`${installing.namespace}/${installing.name} ${installing.version} · FlowHub`} submitLabel={[zh ? '安装' : 'Install', zh ? '正在安装…' : 'Installing…']} close={() => setInstalling(undefined)} submit={target => installHub(installing, target)} done={skill => { const name = installing.title || skill.name; setInstalling(undefined); setRemote(undefined); setRetry(n => n + 1); setNotice(zh ? `已从 FlowHub 安装「${name}」。` : `Installed “${name}” from FlowHub.`) }}/>}
    {publishing && <PublishSkillDialog skill={publishing} zh={zh} busy={busy} close={() => setPublishing(undefined)} submit={version => publish(publishing, version)}/>}
  </section>
}

function HubSkills({ items, query, zh, busy, open, install }: { items: FlowHubSkill[]; query: string; zh: boolean; busy: boolean; open: (item: FlowHubSkill) => void; install: (item: FlowHubSkill) => void }) {
  if (!items.length) return <div className="task-skill-empty"><p>{query ? (zh ? 'FlowHub 上没有匹配的技能。' : 'No matching skills on FlowHub.') : (zh ? 'FlowHub 上还没有技能。可以在「本地」里把技能发布上去。' : 'No skills on FlowHub yet. Publish one from Local.')}</p></div>
  return <div className="task-flow-grid skill-hub-grid">{items.map(item => <article className="flow-library-card flow-hub-card" key={`${item.namespace}/${item.name}:${item.version}`}>
    <button className="flow-card-main" onClick={() => open(item)} aria-label={`${zh ? '预览' : 'Preview'} · ${item.title || item.name}`}><small>{item.namespace}/{item.name}</small><h3>{item.title || item.name}</h3><small>{item.version}{item.installed && ` · ${hubState(item, zh)}`}</small><p>{item.summary || (zh ? '该技能没有填写说明。' : 'This skill has no description.')}</p></button>
    <button className="flow-card-action" disabled={busy} onClick={() => install(item)}><CloudDownload size={15}/>{hubAction(item, zh)}</button>
  </article>)}</div>
}

function HubSkillDetail({ item, zh, busy, back, install }: { item: FlowHubSkill; zh: boolean; busy: boolean; back: () => void; install: () => void }) {
  return <article className="task-skill-detail">
    <header><button className="back-button" aria-label={zh ? '返回技能列表' : 'Back to skills'} title={zh ? '返回技能列表' : 'Back to skills'} onClick={back}><ArrowLeft size={15}/></button><div><h3>{item.title || item.name}</h3><small>{item.namespace}/{item.name} {item.version} · FlowHub{item.installed && ` · ${hubState(item, zh)}`}</small></div><div className="flow-card-actions skill-detail-actions"><button className="flow-card-action" disabled={busy} onClick={install}><CloudDownload size={15}/>{hubAction(item, zh)}</button></div></header>
    {item.summary && <p className="task-skill-summary">{item.summary}</p>}
    {item.readme ? <MarkdownPreview>{item.readme}</MarkdownPreview> : <p>{zh ? '该技能没有正文说明。' : 'This skill has no documentation body.'}</p>}
  </article>
}

// 已从这个包装过时按版本区分「已是最新 / 更新」；本机只有同名技能时提示会覆盖。
function hubState(item: FlowHubSkill, zh: boolean) {
  if (item.installed_version === item.version) return zh ? '已安装' : 'Installed'
  if (item.installed_version) return zh ? `已安装 ${item.installed_version}` : `${item.installed_version} installed`
  return zh ? '本机有同名技能' : 'A local skill has this name'
}
function hubAction(item: FlowHubSkill, zh: boolean) {
  if (!item.installed) return zh ? '安装' : 'Install'
  if (item.installed_version && item.installed_version !== item.version) return zh ? '更新' : 'Update'
  return zh ? '重新安装' : 'Reinstall'
}

// 后端早于本页面时整条路由缺失，直接显示服务端的裸 404 会让人以为技能被删了。
function skillError(error: unknown, zh: boolean, listing: boolean, hub = false) {
  if (hub) {
    if (missingRoute(error)) return zh ? '本地服务还不支持从 FlowHub 安装技能，请重新构建并重启后端后重试。' : 'The local service cannot install skills from FlowHub yet. Rebuild and restart the backend, then retry.'
    return friendlyFlowHubError((error as Error).message, zh)
  }
  if (!(error instanceof ApiError) || error.status !== 404) return (error as Error).message
  if (listing) return zh ? '本地服务没有技能目录接口，请重新构建并重启后端后重试。' : 'The local service has no skill catalog endpoint. Rebuild and restart the backend, then retry.'
  return zh ? '找不到该技能，它可能已从运行器目录中移除。' : 'This skill was not found. It may have been removed from the runner directories.'
}

function hubActionError(error: unknown, zh: boolean) {
  return missingRoute(error) ? skillError(error, zh, false, true) : friendlyFlowHubError((error as Error).message, zh)
}

function SkillDetail({ skill, zh, busy, back, download, publish, remove }: { skill: InstalledSkill; zh: boolean; busy: boolean; back: () => void; download: () => void; publish: () => void; remove?: () => void }) {
  return <article className="task-skill-detail">
    <header><button className="back-button" aria-label={zh ? '返回技能列表' : 'Back to skills'} title={zh ? '返回技能列表' : 'Back to skills'} onClick={back}><ArrowLeft size={15}/></button><div><h3>{skill.name}</h3><small>{skill.version && `${skill.version} · `}{skill.flowhub && `FlowHub ${skill.flowhub.namespace}/${skill.flowhub.name} ${skill.flowhub.version} · `}<code>{skill.path}</code></small></div><div className="flow-card-actions skill-detail-actions"><button className="flow-card-action" disabled={busy} onClick={publish}><Share2 size={15}/>{zh ? '发布' : 'Publish'}</button><button className="flow-card-action" disabled={busy} onClick={download}><Download size={15}/>{zh ? '导出' : 'Export'}</button>{remove && <button className="flow-card-action" disabled={busy} onClick={remove}><Trash2 size={15}/>{zh ? '删除' : 'Delete'}</button>}</div></header>
    {skill.description && <p className="task-skill-summary">{skill.description}</p>}
    {skill.document ? <MarkdownPreview>{skill.document}</MarkdownPreview> : <p>{zh ? '该技能没有正文说明。' : 'This skill has no documentation body.'}</p>}
  </article>
}

const targets: { id: SkillTarget; zh: [string, string]; en: [string, string] }[] = [
  { id: 'agents', zh: ['通用', 'Claude Code 和 Codex 都能使用'], en: ['Shared', 'Available to Claude Code and Codex'] },
  { id: 'claude-code', zh: ['仅 Claude Code', '安装到 ~/.claude/skills'], en: ['Claude Code only', 'Installs to ~/.claude/skills'] },
  { id: 'codex', zh: ['仅 Codex', '安装到 ~/.codex/skills'], en: ['Codex only', 'Installs to ~/.codex/skills'] },
]

function SkillTargets({ zh, name, target, choose }: { zh: boolean; name: string; target: SkillTarget; choose: (target: SkillTarget) => void }) {
  return <fieldset className="skill-targets"><legend>{zh ? '安装到' : 'Install for'}</legend>{targets.map(item => { const [label, hint] = zh ? item.zh : item.en; return <label key={item.id} className={target === item.id ? 'selected' : ''}><input type="radio" name={name} checked={target === item.id} onChange={() => choose(item.id)}/><span><strong>{label}</strong><small>{hint}</small></span></label> })}</fieldset>
}

function SkillImportDialog({ zh, close, install, done }: { zh: boolean; close: () => void; install: (file: File, target: SkillTarget) => Promise<InstalledSkill | undefined>; done: (skill: InstalledSkill) => void }) {
  const dialog = useRef<HTMLDialogElement>(null), id = useId()
  const [file, setFile] = useState<File>(), [target, setTarget] = useState<SkillTarget>('agents')
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  useEffect(() => { const node = dialog.current; if (node && !node.open) node.showModal?.() }, [])
  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!file) return
    setBusy(true); setError('')
    try { const skill = await install(file, target); if (skill) done(skill) }
    catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  return createPortal(<dialog ref={dialog} className="skill-import-dialog" aria-labelledby={`${id}-title`} onCancel={event => { event.preventDefault(); if (!busy) close() }} onKeyDown={event => event.stopPropagation()}>
    <form onSubmit={event => void submit(event)}>
      <header><h2 id={`${id}-title`}>{zh ? '导入技能' : 'Import skill'}</h2><button type="button" className="skill-dialog-close" aria-label={zh ? '关闭' : 'Close'} disabled={busy} onClick={close}><X size={18}/></button></header>
      <p>{zh ? '选择技能压缩包（.zip / .skill）或单个 SKILL.md。' : 'Choose a skill archive (.zip / .skill) or a single SKILL.md.'}</p>
      <label className="skill-file-picker"><Upload size={18}/><span>{file ? file.name : (zh ? '选择文件' : 'Choose a file')}</span><input type="file" accept=".zip,.skill,.md,application/zip,text/markdown" onChange={event => { setFile(event.target.files?.[0]); setError('') }}/></label>
      <SkillTargets zh={zh} name={`${id}-target`} target={target} choose={setTarget}/>
      {error && <p className="skill-dialog-error" role="alert">{error}</p>}
      <footer><button type="button" className="skill-secondary" disabled={busy} onClick={close}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className="skill-primary" disabled={busy || !file}>{busy ? (zh ? '正在导入…' : 'Importing…') : (zh ? '导入' : 'Import')}</button></footer>
    </form>
  </dialog>, document.body)
}

// 从 FlowHub 安装时只需选择安装位置。
function SkillTargetDialog({ zh, title, hint, submitLabel, close, submit, done }: { zh: boolean; title: string; hint: string; submitLabel: [string, string]; close: () => void; submit: (target: SkillTarget) => Promise<InstalledSkill | undefined>; done: (skill: InstalledSkill) => void }) {
  const dialog = useRef<HTMLDialogElement>(null), id = useId()
  const [target, setTarget] = useState<SkillTarget>('agents'), [busy, setBusy] = useState(false), [error, setError] = useState('')
  useEffect(() => { const node = dialog.current; if (node && !node.open) node.showModal?.() }, [])
  async function confirm(event: FormEvent) {
    event.preventDefault()
    setBusy(true); setError('')
    try { const skill = await submit(target); if (skill) done(skill) }
    catch (e) { setError(hubActionError(e, zh)) } finally { setBusy(false) }
  }
  return createPortal(<dialog ref={dialog} className="skill-import-dialog" aria-labelledby={`${id}-title`} onCancel={event => { event.preventDefault(); if (!busy) close() }} onKeyDown={event => event.stopPropagation()}>
    <form onSubmit={event => void confirm(event)}>
      <header><h2 id={`${id}-title`}>{title}</h2><button type="button" className="skill-dialog-close" aria-label={zh ? '关闭' : 'Close'} disabled={busy} onClick={close}><X size={18}/></button></header>
      <p>{hint}</p>
      <SkillTargets zh={zh} name={`${id}-target`} target={target} choose={setTarget}/>
      {error && <p className="skill-dialog-error" role="alert">{error}</p>}
      <footer><button type="button" className="skill-secondary" disabled={busy} onClick={close}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className="skill-primary" disabled={busy}>{busy ? submitLabel[1] : submitLabel[0]}</button></footer>
    </form>
  </dialog>, document.body)
}

function PublishSkillDialog({ skill, zh, busy, close, submit }: { skill: InstalledSkill; zh: boolean; busy: boolean; close: () => void; submit: (version: string) => Promise<void> }) {
  const [version, setVersion] = useState(nextSkillVersion(skill)), [error, setError] = useState('')
  return <div className="flow-publish-backdrop" role="presentation" onMouseDown={event => { if (event.target === event.currentTarget && !busy) close() }}><form className="flow-publish-dialog flow-publish-compact" aria-label={zh ? '发布技能' : 'Publish skill'} onSubmit={event => { event.preventDefault(); setError(''); void submit(version.trim()).catch(e => setError(hubActionError(e, zh))) }}>
    <h3>{skill.flowhub ? (zh ? '发布新版本' : 'Publish new version') : (zh ? '发布到 FlowHub' : 'Publish to FlowHub')}</h3>
    <div className="flow-publish-fields"><label>{zh ? '版本' : 'Version'}<input required pattern="(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9a-z\-]+(\.[0-9a-z\-]+)*)?" title={zh ? '小写语义化版本，例如 1.2.0 或 1.2.0-rc.1' : 'Lowercase semantic version, such as 1.2.0 or 1.2.0-rc.1'} value={version} onChange={e => setVersion(e.target.value)}/><small>{skill.flowhub ? `${skill.flowhub.namespace}/${skill.flowhub.name} · ${zh ? '上次' : 'last'} ${skill.flowhub.version}` : (zh ? '发布后其他人可以在 FlowHub 里安装；同一版本不能覆盖。' : 'Others can install it from FlowHub. A published version cannot be overwritten.')}</small></label></div>
    {error && <p className="skill-dialog-error" role="alert">{error}</p>}
    <div><button type="button" onClick={close} disabled={busy}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className="primary" disabled={busy}>{busy ? (zh ? '发布中…' : 'Publishing…') : (zh ? '发布' : 'Publish')}</button></div>
  </form></div>
}

// 默认版本：SKILL.md 里写了新版本就用它，否则在上次发布的版本上加一个修订号，都没有时从 1.0.0 开始。
function nextSkillVersion(skill: InstalledSkill) {
  const semver = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9a-z.-]+)?$/
  if (skill.version && semver.test(skill.version) && skill.version !== skill.flowhub?.version) return skill.version
  const match = skill.flowhub?.version.match(/^(\d+)\.(\d+)\.(\d+)$/)
  return match ? `${match[1]}.${match[2]}.${Number(match[3]) + 1}` : '1.0.0'
}

function saveBlob(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = name
  document.body.appendChild(link)
  link.click()
  link.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}

// 同一个技能可能被各运行器各装一份；筛选按每个运行器自己是否装了它判断，界面上不展示来源。
function runtimes(skill: InstalledSkill) { return skill.sources?.length ? skill.sources : [skill.source] }

function filterLabel(value: RuntimeFilter, zh: boolean) { return value === 'all' ? (zh ? '全部' : 'All') : sourceLabel(value, zh) }

function sourceLabel(source: string, zh: boolean) {
  if (source === 'claude-code') return 'Claude Code'
  if (source === 'codex') return 'Codex'
  if (source === 'agents') return zh ? '通用' : 'Shared'
  return source
}
