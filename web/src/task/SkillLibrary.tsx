import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { ArrowLeft, Check, Download, LayoutGrid, List, Package, Search, Trash2, Upload, X } from 'lucide-react'
import { ApiError, deleteSkill, exportSkill, shareAllSkills, shareSkill, getSkill, importSkill, listSkills, type InstalledSkill, type SkillTarget } from '../api'
import { useConfirmation } from '../Confirmation'
import { MarkdownPreview } from '../MarkdownField'
import { SkillListView } from './SkillSync'
import { savePreference } from './PanelResize'
import './skill-runtimes.css'

// 技能由各运行时自己加载；筛选按「这个运行时实际会加载」算（见后端 skill_runtimes.go）。
const allRuntimes = ['claude-code', 'codex', 'deepseek', 'grok'] as const
const runtimeFilters = ['all', ...allRuntimes] as const
type RuntimeFilter = typeof runtimeFilters[number]

// 技能由运行器 CLI 自己装载；这里展示已安装的技能，支持导入、导出和删除（删除进回收站）。
// 本地技能可以切换卡片和列表两种视图；连接了推理服务时，列表视图逐行管理哪些技能同步过去供远程执行使用。
export function SkillLibrary({ zh }: { zh: boolean }) {
  const [skills, setSkills] = useState<InstalledSkill[]>([]), [roots, setRoots] = useState<string[]>([])
  const [query, setQuery] = useState(''), [runtime, setRuntime] = useState<RuntimeFilter>('all')
  const [selected, setSelected] = useState<InstalledSkill>(), [detail, setDetail] = useState<InstalledSkill>()
  const [view, setView] = useState<'grid' | 'list'>(() => { try { return localStorage.getItem('milo.skills.view') === 'list' ? 'list' : 'grid' } catch { return 'grid' } })
  const chooseView = (value: 'grid' | 'list') => { setView(value); savePreference('milo.skills.view', value) }
  const [loading, setLoading] = useState(true), [error, setError] = useState(''), [retry, setRetry] = useState(0)
  const [importing, setImporting] = useState(false), [busy, setBusy] = useState(false), [notice, setNotice] = useState('')
  const { confirm, confirmation } = useConfirmation()
  async function download(skill: InstalledSkill) {
    setBusy(true); setNotice('')
    try { saveBlob(await exportSkill(skill), `${skill.id}.zip`); setNotice(zh ? `已导出「${skill.name}」。` : `Exported “${skill.name}”.`) }
    catch (e) { setNotice((e as Error).message) } finally { setBusy(false) }
  }
  // 删除会移除 Milo 能看到的全部副本；实体目录进回收站，可手动恢复。
  async function remove(skill: InstalledSkill) {
    if (!await confirm(zh ? `删除技能「${skill.name}」？所有运行时都将不再加载它，文件会移到 Milo 数据目录的回收站。` : `Delete “${skill.name}”? No runtime will load it anymore. Its files move to the Milo data trash.`)) return
    setBusy(true); setNotice('')
    try { await deleteSkill(skill.id); setSelected(undefined); setRetry(n => n + 1); setNotice(zh ? `已删除「${skill.name}」。` : `Deleted “${skill.name}”.`) }
    catch (e) { setNotice((e as Error).message) } finally { setBusy(false) }
  }
  // 让一个或全部技能所有运行时都能用：放进共享目录 ~/.agents/skills，再软链给 Claude Code；重复的副本进回收站。
  async function share(skill?: InstalledSkill) {
    setBusy(true); setNotice('')
    try {
      if (skill) { await shareSkill(skill.id); setNotice(zh ? `「${skill.name}」现在所有运行时都能用。` : `“${skill.name}” now works on every runtime.`) }
      else { const value = await shareAllSkills(); setNotice(value.failed.length ? (zh ? `已对齐 ${value.shared.length} 个，${value.failed.length} 个没成功：${value.failed.join('；')}` : `Aligned ${value.shared.length}; ${value.failed.length} failed: ${value.failed.join('; ')}`) : (zh ? `已对齐 ${value.shared.length} 个技能，现在所有运行时都能用。` : `Aligned ${value.shared.length} skills for every runtime.`)) }
      setRetry(n => n + 1)
    } catch (e) { setNotice((e as Error).message) } finally { setBusy(false) }
  }
  async function install(file: File, target: SkillTarget) {
    try { return await importSkill(file, target) }
    catch (e) {
      if (!(e instanceof ApiError) || e.status !== 409) throw e
      if (!await confirm(zh ? `${e.message}覆盖它吗？旧版本会移到 Milo 数据目录的回收站。` : `${e.message} Replace it? The old version moves to the Milo data trash.`)) return
      return importSkill(file, target, true)
    }
  }
  useEffect(() => {
    let current = true
    setLoading(true); setError(''); setDetail(undefined)
    const request: Promise<void> = selected ? getSkill(selected.id, selected.source).then(value => { if (current) setDetail(value) })
      : listSkills(query).then(value => { if (current) { setSkills(value.skills); setRoots(value.roots) } })
    void request.catch(e => { if (current) setError(skillError(e, zh, !selected)) }).finally(() => { if (current) setLoading(false) })
    return () => { current = false }
  }, [selected, query, retry, zh])
  const visible = skills.filter(skill => runtime === 'all' || runtimes(skill).includes(runtime))
  const partial = skills.filter(skill => !skill.builtin && runtimes(skill).length < allRuntimes.length)
  return <section className="task-skill-library" aria-label={zh ? '技能' : 'Skills'}>
    {confirmation}
    {!selected && <div className="task-skill-toolbar"><div className="task-skill-search"><Search size={16} aria-hidden="true"/><input aria-label={zh ? '搜索技能' : 'Search skills'} value={query} onChange={event => setQuery(event.target.value)} placeholder={zh ? '搜索技能' : 'Search skills'}/>{!!query && <button type="button" className="task-skill-clear" aria-label={zh ? '清除搜索' : 'Clear search'} onClick={() => setQuery('')}><X size={14}/></button>}</div><button type="button" className="skill-import-button" onClick={() => { setNotice(''); setImporting(true) }}><Upload size={15}/>{zh ? '导入技能' : 'Import skill'}</button></div>}
    {notice && <p className="milo-hub-notice" role="status">{notice}</p>}
    {loading ? <p role="status">{zh ? '正在加载…' : 'Loading…'}</p>
      : error ? <div role="alert"><p>{error}</p><button onClick={() => setRetry(n => n + 1)}>{zh ? '重试' : 'Retry'}</button>{selected && <button onClick={() => setSelected(undefined)}>{zh ? '返回技能列表' : 'Back to skills'}</button>}</div>
      : detail ? <SkillDetail skill={detail} zh={zh} busy={busy} share={() => void share(detail)} back={() => setSelected(undefined)} download={() => void download(detail)} remove={detail.builtin ? undefined : () => void remove(detail)}/>
      : skills.length ? <>
        <div className="task-skill-bar">
          <h2 className="task-skill-heading">{zh ? '已安装' : 'Installed'}<span>{visible.length}</span></h2>
          <div className="task-skill-bar-tools">
            <div className="task-skill-filters" role="group" aria-label={zh ? '按运行时筛选' : 'Filter by runtime'}>{runtimeFilters.map(value => <button key={value} type="button" aria-pressed={runtime === value} onClick={() => setRuntime(value)}>{filterLabel(value, zh)}<small>{value === 'all' ? skills.length : skills.filter(skill => runtimes(skill).includes(value)).length}</small></button>)}</div>
            <div className="task-skill-views" role="group" aria-label={zh ? '视图' : 'View'}><button type="button" aria-pressed={view === 'grid'} aria-label={zh ? '卡片视图' : 'Card view'} title={zh ? '卡片视图' : 'Card view'} onClick={() => chooseView('grid')}><LayoutGrid size={16} aria-hidden="true"/></button><button type="button" aria-pressed={view === 'list'} aria-label={zh ? '列表视图（管理同步到推理服务的技能）' : 'List view (manage skills synced to the inference service)'} title={zh ? '列表视图：管理同步到推理服务的技能' : 'List view: manage skills synced to the inference service'} onClick={() => chooseView('list')}><List size={16} aria-hidden="true"/></button></div>
          </div>
        </div>
        {partial.length > 0 && <div className="skill-align-banner" role="note"><p>{zh ? `${partial.length} 个技能只有部分运行时能用。` : `${partial.length} skills only work on some runtimes.`}</p><button type="button" className="flow-card-action" disabled={busy} onClick={() => void share()}><Check size={15}/>{zh ? '全部改成所有运行时可用' : 'Make all work everywhere'}</button></div>}
        {visible.length && view === 'list' ? <SkillListView zh={zh} skills={visible} query={query} includeProject={runtime === 'all' || runtime === 'claude-code' || runtime === 'grok'} open={setSelected}/>
        : visible.length ? <div className="task-flow-grid">{visible.map(skill => <article className="flow-library-card" key={`${skill.source}/${skill.id}`}><button className="flow-card-main" onClick={() => setSelected(skill)} aria-label={`${zh ? '查看技能' : 'View skill'} · ${skill.name}`}><Package size={22}/><h3>{skill.name}</h3><p>{skill.description || (zh ? '该技能没有填写说明。' : 'This skill has no description.')}</p><RuntimeChips skill={skill} zh={zh}/></button><div className="flow-card-actions"><button className="flow-card-action" disabled={busy} onClick={() => void download(skill)}><Download size={15}/>{zh ? '导出' : 'Export'}</button>{!skill.builtin && <button className="flow-card-action" disabled={busy} onClick={() => void remove(skill)}><Trash2 size={15}/>{zh ? '删除' : 'Delete'}</button>}</div></article>)}</div>
          : <div className="task-skill-empty"><p>{zh ? `${filterLabel(runtime, zh)} 下没有已安装的技能。` : `No skills installed for ${filterLabel(runtime, zh)}.`}</p></div>}
      </>
      : <div className="task-skill-empty"><p>{query ? (zh ? '没有匹配的技能。' : 'No matching skills.') : (zh ? '本机还没有已安装的技能。可以点「导入技能」安装，或由运行器 CLI 自行安装。' : 'No skills installed on this machine. Use Import skill, or install them with the runner CLI.')}</p>{!query && !!roots.length && <ul>{roots.map(root => <li key={root}><code>{root}</code></li>)}</ul>}</div>}
    {importing && <SkillImportDialog zh={zh} close={() => setImporting(false)} install={install} done={skill => { setImporting(false); setQuery(''); setRetry(n => n + 1); setNotice(zh ? `已导入「${skill.name}」。` : `Imported “${skill.name}”.`) }}/>}
  </section>
}

// 后端早于本页面时整条路由缺失，直接显示服务端的裸 404 会让人以为技能被删了。
function skillError(error: unknown, zh: boolean, listing: boolean) {
  if (!(error instanceof ApiError) || error.status !== 404) return (error as Error).message
  if (listing) return zh ? '本地服务没有技能目录接口，请重新构建并重启后端后重试。' : 'The local service has no skill catalog endpoint. Rebuild and restart the backend, then retry.'
  return zh ? '找不到该技能，它可能已从运行器目录中移除。' : 'This skill was not found. It may have been removed from the runner directories.'
}

function SkillDetail({ skill, zh, busy, share, back, download, remove }: { skill: InstalledSkill; zh: boolean; busy: boolean; share: () => void; back: () => void; download: () => void; remove?: () => void }) {
  const partial = !skill.builtin && runtimes(skill).length < allRuntimes.length
  return <article className="task-skill-detail">
    <header><button className="back-button" aria-label={zh ? '返回技能列表' : 'Back to skills'} title={zh ? '返回技能列表' : 'Back to skills'} onClick={back}><ArrowLeft size={15}/></button><div><h3>{skill.name}</h3><small>{skill.version && `${skill.version} · `}<code>{skill.path}</code></small></div><div className="flow-card-actions skill-detail-actions"><button className="flow-card-action" disabled={busy} onClick={download}><Download size={15}/>{zh ? '导出' : 'Export'}</button>{remove && <button className="flow-card-action" disabled={busy} onClick={remove}><Trash2 size={15}/>{zh ? '删除' : 'Delete'}</button>}</div></header>
    {skill.description && <p className="task-skill-summary">{skill.description}</p>}
    <div className="skill-runtime-row"><span>{zh ? '能用的运行时' : 'Works on'}</span><RuntimeChips skill={skill} zh={zh}/>{partial && <button type="button" className="flow-card-action" disabled={busy} onClick={share}><Check size={15}/>{zh ? '让所有运行时都能用' : 'Make it work everywhere'}</button>}{skill.builtin && <small>{zh ? 'Codex 自带，只能在 Codex 里用' : 'Ships with Codex; Codex only'}</small>}</div>
    {skill.document ? <MarkdownPreview>{skill.document}</MarkdownPreview> : <p>{zh ? '该技能没有正文说明。' : 'This skill has no documentation body.'}</p>}
  </article>
}

const targets: { id: SkillTarget; zh: [string, string]; en: [string, string] }[] = [
  { id: 'agents', zh: ['所有运行时', 'Claude Code、Codex、DeepSeek、Grok 都能用（~/.agents/skills）'], en: ['Every runtime', 'Claude Code, Codex, DeepSeek and Grok (~/.agents/skills)'] },
  { id: 'claude-code', zh: ['Claude Code', '~/.claude/skills，Grok 也会读取'], en: ['Claude Code', '~/.claude/skills; Grok reads it too'] },
  { id: 'codex', zh: ['仅 Codex', '~/.codex/skills'], en: ['Codex only', '~/.codex/skills'] },
  { id: 'deepseek', zh: ['仅 DeepSeek', '~/.dsh/skills'], en: ['DeepSeek only', '~/.dsh/skills'] },
  { id: 'grok', zh: ['仅 Grok', '~/.grok/skills'], en: ['Grok only', '~/.grok/skills'] },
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
function runtimes(skill: InstalledSkill) { return skill.runtimes || [] }

// 每个技能标出四个运行时各自能不能用：能用的实心，不能用的淡显。
function RuntimeChips({ skill, zh }: { skill: InstalledSkill; zh: boolean }) {
  const on = runtimes(skill)
  return <span className="skill-runtime-chips" aria-label={zh ? `能用的运行时：${on.map(r => sourceLabel(r, zh)).join('、') || '无'}` : `Works on: ${on.map(r => sourceLabel(r, zh)).join(', ') || 'none'}`}>{allRuntimes.map(r => <span key={r} className={on.includes(r) ? 'on' : 'off'} aria-hidden="true">{sourceLabel(r, zh)}</span>)}</span>
}

function filterLabel(value: RuntimeFilter, zh: boolean) { return value === 'all' ? (zh ? '全部' : 'All') : sourceLabel(value, zh) }

function sourceLabel(source: string, zh: boolean) {
  if (source === 'claude-code') return 'Claude Code'
  if (source === 'codex') return 'Codex'
  if (source === 'deepseek') return 'DeepSeek'
  if (source === 'grok') return 'Grok'
  if (source === 'agents') return zh ? '所有运行时' : 'Every runtime'
  return source
}
