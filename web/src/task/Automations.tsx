import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ChevronRight, CircleAlert, CircleCheck, CircleDashed, CircleMinus, CircleX, ExternalLink, Folder, LoaderCircle, Moon, Pause, Pencil, Play, Plus, Trash2 } from 'lucide-react'
import { Automation as CalendarClock } from '../ui/MiloIcons'
import { useConfirmation } from '../Confirmation'
import { MarkdownContent } from '../MarkdownContent'
import { AutomationForm, AutomationTemplates } from './AutomationForm'
import { automationAPI, automationState, describeSchedule, formatDuration, formatWhen, runStatusText, runtimeText, sessionText, untilText, type Automation, type AutomationRun, type AutomationRunStatus } from './automation'
import type { AutomationTemplate } from './automationTemplates'
import type { Task } from './model'
import { missingRoute } from './apiErrors'
import './automations.css'

type Filter = 'all' | 'enabled' | 'disabled' | 'attention'
type Editing = { automation?: Automation; template?: AutomationTemplate; templates?: boolean }

// 有运行中的自动化时加快刷新，让运行记录及时收口；页面在后台时不轮询。
function useAutomations(zh: boolean) {
  const [items, setItems] = useState<Automation[]>([]), [loading, setLoading] = useState(true), [error, setError] = useState('')
  const [epoch, setEpoch] = useState(0)
  const running = useRef(false)
  running.current = items.some(item => item.runs.at(-1)?.status === 'running')
  useEffect(() => {
    const abort = new AbortController(); let timer: ReturnType<typeof setTimeout>
    async function poll() {
      if (!document.hidden) {
        try { const value = await automationAPI.list(abort.signal); if (!abort.signal.aborted) { setItems(value); setError('') } }
        catch (e) { if (!abort.signal.aborted) setError(missingRoute(e) ? (zh ? '当前运行的 Milo 后端版本较旧，还不支持自动化。重启后端后即可使用。' : 'The running Milo backend is too old for automations. Restart the backend to use them.') : (e as Error).message) }
        finally { if (!abort.signal.aborted) setLoading(false) }
      }
      if (!abort.signal.aborted) timer = setTimeout(poll, running.current ? 1500 : 5000)
    }
    void poll(); return () => { abort.abort(); clearTimeout(timer) }
  }, [epoch, zh])
  function accept(value: Automation) { setItems(current => current.some(item => item.id === value.id) ? current.map(item => item.id === value.id ? value : item) : [value, ...current]) }
  function drop(id: string) { setItems(current => current.filter(item => item.id !== id)) }
  return { items, loading, error, accept, drop, refresh: () => setEpoch(value => value + 1) }
}

export function AutomationPage({ zh, tasks, focus, openTask, toggle }: { zh: boolean; tasks: Task[]; focus?: { id: string }; openTask: (id: string) => void; toggle?: ReactNode }) {
  const data = useAutomations(zh)
  const [selectedId, setSelectedId] = useState(() => focus?.id || localStorage.getItem('milo.automation.selected') || '')
  const [filter, setFilter] = useState<Filter>('all')
  const [editing, setEditing] = useState<Editing>()
  const [busy, setBusy] = useState(''), [notice, setNotice] = useState('')
  const { confirm, confirmation } = useConfirmation()
  useEffect(() => { if (focus?.id) setSelectedId(focus.id) }, [focus])
  function select(id: string) { setSelectedId(id); setNotice(''); try { localStorage.setItem('milo.automation.selected', id) } catch { /* 只是记住上次选中。 */ } }
  const counts = useMemo(() => ({ all: data.items.length, enabled: data.items.filter(item => item.enabled).length, disabled: data.items.filter(item => !item.enabled).length, attention: data.items.filter(needsAttention).length }), [data.items])
  const visible = data.items.filter(item => filter === 'all' || filter === 'enabled' && item.enabled || filter === 'disabled' && !item.enabled || filter === 'attention' && needsAttention(item))
  const selected = data.items.find(item => item.id === selectedId) || visible[0]
  async function act(key: string, action: () => Promise<void>) {
    if (busy) return
    setBusy(key); setNotice('')
    try { await action() } catch (e) { setNotice((e as Error).message) } finally { setBusy('') }
  }
  const runNow = (item: Automation) => act(`run:${item.id}`, async () => { data.accept(await automationAPI.run(item.id)) })
  const toggleEnabled = (item: Automation) => act(`enabled:${item.id}`, async () => { data.accept(await automationAPI.setEnabled(item.id, !item.enabled)) })
  async function remove(item: Automation) {
    if (!await confirm(zh ? `删除自动化「${item.title}」？它不会再运行，已经生成的任务会保留。` : `Delete “${item.title}”? It will stop running; tasks it created are kept.`)) return
    await act(`delete:${item.id}`, async () => { await automationAPI.remove(item.id); data.drop(item.id); if (selectedId === item.id) select('') })
  }
  const header = <header className="task-header automation-header">
    {toggle}
    <div><h1><CalendarClock size={17} aria-hidden="true" />{zh ? '自动化' : 'Automations'}{!!data.items.length && <small>{zh ? `共 ${data.items.length} 条` : `${data.items.length} total`}</small>}</h1></div>
    <button type="button" className="skill-primary automation-new" onClick={() => setEditing({})}><Plus size={16} aria-hidden="true" />{zh ? '新建自动化' : 'New automation'}</button>
  </header>
  const form = editing && <AutomationForm zh={zh} automation={editing.automation} template={editing.template} startWithTemplates={editing.templates} tasks={tasks} close={() => setEditing(undefined)} saved={value => { data.accept(value); select(value.id); setEditing(undefined); setFilter('all') }} />
  if (data.loading && !data.items.length) return <>{header}<section className="automation-page"><p className="automation-loading" role="status">{zh ? '正在加载…' : 'Loading…'}</p></section></>
  if (!data.items.length) return <>{header}{form}{confirmation}<section className="automation-page automation-empty">
    {data.error ? <div role="alert" className="automation-empty-hero"><p>{data.error}</p><button type="button" className="automation-ghost" onClick={data.refresh}>{zh ? '重试' : 'Retry'}</button></div> : <>
      <div className="automation-empty-hero"><span className="automation-empty-mark"><CalendarClock size={26} aria-hidden="true" /></span><h2>{zh ? '让 Agent 按时替你跑' : 'Let agents run on a schedule'}</h2><p>{zh ? '定时巡检、每日晨报、周报草稿……设好计划后，Milo 在后台按时运行，结果留在任务里随时查看。' : 'Checks, morning briefs, weekly drafts… Milo runs them in the background, keeps results in tasks and can post to your group chat.'}</p><button type="button" className="skill-primary" onClick={() => setEditing({})}><Plus size={16} aria-hidden="true" />{zh ? '新建自动化' : 'New automation'}</button></div>
      <h3 className="automation-empty-heading">{zh ? '从模板开始' : 'Start from a template'}</h3>
      <AutomationTemplates zh={zh} compact pick={template => setEditing({ template })} />
    </>}
  </section></>
  return <>{header}{form}{confirmation}<section className="automation-page">
    <aside className="automation-list" aria-label={zh ? '自动化列表' : 'Automations'}>
      <div className="automation-filters task-skill-filters" role="group" aria-label={zh ? '筛选' : 'Filter'}>{(['all', 'enabled', 'disabled', 'attention'] as Filter[]).filter(value => value !== 'attention' || counts.attention).map(value => <button key={value} type="button" aria-pressed={filter === value} onClick={() => setFilter(value)}>{filterText(value, zh)}<small>{counts[value]}</small></button>)}</div>
      {visible.length ? <AutomationGroups items={visible} zh={zh} selectedId={selected?.id} select={select} runNow={runNow} busy={busy} /> : <p className="automation-list-empty">{zh ? '没有符合条件的自动化。' : 'Nothing matches this filter.'}</p>}
    </aside>
    {selected ? <AutomationDetail key={selected.id} item={selected} zh={zh} busy={busy} notice={notice} tasks={tasks} openTask={openTask} runNow={() => void runNow(selected)} edit={() => setEditing({ automation: selected })} toggle={() => void toggleEnabled(selected)} remove={() => void remove(selected)} /> : <section className="automation-detail" />}
  </section></>
}

function needsAttention(item: Automation) { const state = automationState(item); return state === 'failed' || state === 'action' }

function filterText(filter: Filter, zh: boolean) {
  return { all: zh ? '全部' : 'All', enabled: zh ? '启用' : 'On', disabled: zh ? '停用' : 'Off', attention: zh ? '需关注' : 'Issues' }[filter]
}

// 列表按工作目录分组，与任务侧栏一致；组内启用的在前，再按最近运行排序。
function AutomationGroups({ items, zh, selectedId, select, runNow, busy }: { items: Automation[]; zh: boolean; selectedId?: string; select: (id: string) => void; runNow: (item: Automation) => void; busy: string }) {
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({})
  const groups = new Map<string, { name: string; path: string; items: Automation[] }>()
  for (const item of items) {
    const key = item.workspace?.path || ''
    const group = groups.get(key) || { name: item.workspace?.name || (zh ? '未指定目录' : 'No folder'), path: key, items: [] }
    group.items.push(item); groups.set(key, group)
  }
  const ordered = [...groups.values()].sort((a, b) => Number(!a.path) - Number(!b.path) || a.name.localeCompare(b.name))
  return <>{ordered.map(group => {
    const shut = !!collapsed[group.path]
    group.items.sort((a, b) => Number(b.enabled) - Number(a.enabled) || Date.parse(b.runs.at(-1)?.started_at || b.created_at) - Date.parse(a.runs.at(-1)?.started_at || a.created_at))
    return <section key={group.path} className="automation-group">
      {ordered.length > 1 && <button type="button" className="automation-group-toggle" title={group.path || group.name} aria-expanded={!shut} onClick={() => setCollapsed(current => ({ ...current, [group.path]: !shut }))}><ChevronRight size={13} aria-hidden="true" /><Folder size={13} aria-hidden="true" /><span>{group.name}</span><small>{group.items.length}</small></button>}
      {!shut && group.items.map(item => <AutomationListItem key={item.id} item={item} zh={zh} selected={item.id === selectedId} select={() => select(item.id)} runNow={() => runNow(item)} busy={!!busy} />)}
    </section>
  })}</>
}

function AutomationListItem({ item, zh, selected, select, runNow, busy }: { item: Automation; zh: boolean; selected: boolean; select: () => void; runNow: () => void; busy: boolean }) {
  const state = automationState(item), last = item.runs.at(-1)
  const lastText = last ? `${zh ? '上次' : 'Last'} ${formatWhen(last.started_at, zh)}` : ''
  let subtitle: string
  if (state === 'running') subtitle = zh ? '运行中…' : 'Running…'
  else if (!item.enabled && item.trigger === 'schedule') subtitle = [zh ? '已停用' : 'Disabled', lastText].filter(Boolean).join(' · ')
  else if (item.trigger === 'manual' || !item.next_run_at) subtitle = lastText || (zh ? '仅手动运行' : 'Manual only')
  else subtitle = [lastText, `${zh ? '下次' : 'Next'} ${formatWhen(item.next_run_at, zh)}（${untilText(item.next_run_at, zh)}）`].filter(Boolean).join(' · ')
  return <div className={`automation-item ${selected ? 'is-selected' : ''} ${!item.enabled && item.trigger === 'schedule' ? 'is-disabled' : ''}`}>
    <button type="button" className="automation-item-main" aria-current={selected ? 'true' : undefined} onClick={select}>
      <span className="automation-item-title"><span className={`automation-dot is-${state}`} aria-hidden="true" /><b>{item.title}</b>{item.mode === 'script' && <em>{zh ? '脚本' : 'Script'}</em>}{item.once && <em>{zh ? '一次' : 'Once'}</em>}</span>
      <span className="automation-item-sub">{subtitle}</span>
    </button>
    <button type="button" className="automation-item-run" title={zh ? '立即运行' : 'Run now'} aria-label={`${zh ? '立即运行' : 'Run now'} · ${item.title}`} disabled={busy || state === 'running'} onClick={runNow}><Play size={13} /></button>
  </div>
}

function AutomationDetail({ item, zh, busy, notice, tasks, openTask, runNow, edit, toggle, remove }: { item: Automation; zh: boolean; busy: string; notice: string; tasks: Task[]; openTask: (id: string) => void; runNow: () => void; edit: () => void; toggle: () => void; remove: () => void }) {
  const state = automationState(item), running = state === 'running'
  const [expanded, setExpanded] = useState(false)
  const bound = item.session === 'bind' ? tasks.find(task => task.id === item.task_id) : undefined
  const meta = [describeSchedule(item, zh), item.mode === 'script' ? (zh ? '仅运行脚本' : 'Script') : [runtimeText(item.runtime), item.model].filter(Boolean).join(' · '), item.mode === 'agent' && (item.session === 'bind' ? `${zh ? '绑定' : 'Bound to'}「${(bound?.name || bound?.goal || item.task_id || '').split('\n')[0].slice(0, 24)}」` : sessionText(item.session, zh)), item.workspace?.name].filter(Boolean)
  const features = [item.quiet && (zh ? '没事不说话' : 'Quiet when idle'), item.precheck && (zh ? '前置检查' : 'Pre-check'), item.notify.feishu_webhook && (zh ? '飞书通知' : 'Feishu'), item.notify.wecom_webhook && (zh ? '企业微信通知' : 'WeCom'), item.notify.only_issues && (zh ? '仅异常通知' : 'Issues only'), item.permission_mode === 'ask' && item.mode === 'agent' && (zh ? '请求批准' : 'Asks approval')].filter(Boolean) as string[]
  const body = item.mode === 'script' ? item.script || '' : item.prompt || ''
  const long = body.split('\n').length > 5 || body.length > 320
  const runs = [...item.runs].reverse()
  return <section className="automation-detail" aria-label={item.title}>
    <header className="automation-detail-head">
      <div><h2>{item.title}</h2><p>{meta.join(' · ')}</p></div>
      <div className="automation-actions">
        <button type="button" className="flow-card-action" disabled={!!busy || running} onClick={runNow}>{busy === `run:${item.id}` ? <LoaderCircle size={15} className="automation-spin" /> : <Play size={15} />}{zh ? '立即运行' : 'Run now'}</button>
        <button type="button" className="flow-card-action" disabled={!!busy} onClick={edit}><Pencil size={15} />{zh ? '编辑' : 'Edit'}</button>
        {item.trigger === 'schedule' && <button type="button" className="flow-card-action" disabled={!!busy} onClick={toggle}>{item.enabled ? <Pause size={15} /> : <Play size={15} />}{item.enabled ? (zh ? '停用' : 'Disable') : (zh ? '启用' : 'Enable')}</button>}
        <button type="button" className="flow-card-action" disabled={!!busy} onClick={remove}><Trash2 size={15} />{zh ? '删除' : 'Delete'}</button>
      </div>
    </header>
    {notice && <p className="automation-notice" role="alert">{notice}</p>}
    <div className="automation-next">
      <CalendarClock size={16} aria-hidden="true" />
      {running ? <span>{zh ? '正在运行，完成后会出现在下方记录里。' : 'Running now; the result will appear below.'}</span>
        : item.trigger === 'manual' ? <span>{zh ? '仅在点「立即运行」时运行。' : 'Runs only when you click Run now.'}</span>
        : !item.enabled ? <span>{zh ? '已停用，不会自动运行。' : 'Disabled; it will not run automatically.'}</span>
        : item.next_run_at ? <span>{zh ? '下次运行' : 'Next run'} <b>{formatWhen(item.next_run_at, zh)}</b><small>{untilText(item.next_run_at, zh)}</small></span>
        : <span>{zh ? '没有后续运行时间。' : 'No upcoming runs.'}</span>}
      {!!features.length && <span className="automation-chips">{features.map(text => <span key={text} className="automation-chip">{text}</span>)}</span>}
    </div>
    <div className={`automation-body-card ${item.mode === 'script' ? 'is-code' : ''} ${long && !expanded ? 'is-clamped' : ''}`}>
      <span className="automation-body-label">{item.mode === 'script' ? (zh ? '脚本' : 'Script') : (zh ? '提示词' : 'Prompt')}</span>
      {item.mode === 'script' ? <pre>{body}</pre> : <p>{body}</p>}
      {item.precheck && <><span className="automation-body-label">{zh ? '前置检查' : 'Pre-check'}</span><pre>{item.precheck}</pre></>}
      {long && <button type="button" className="automation-link" onClick={() => setExpanded(!expanded)}>{expanded ? (zh ? '收起' : 'Show less') : (zh ? '展开全部' : 'Show all')}</button>}
    </div>
    <h3 className="automation-runs-heading">{zh ? '最近运行' : 'Recent runs'}<small>{item.run_count}</small></h3>
    {runs.length ? <div className="automation-runs">{runs.map(run => <RunCard key={run.id} run={run} zh={zh} openTask={openTask} />)}</div>
      : <p className="automation-runs-empty">{zh ? '还没有运行记录。点「立即运行」先试一次，确认结果符合预期。' : 'No runs yet. Click Run now to try it once.'}</p>}
  </section>
}

const statusIcon: Record<AutomationRunStatus, typeof CircleCheck> = { running: LoaderCircle, succeeded: CircleCheck, quiet: Moon, action: CircleAlert, failed: CircleX, skipped: CircleMinus, cancelled: CircleDashed }

function RunCard({ run, zh, openTask }: { run: AutomationRun; zh: boolean; openTask: (id: string) => void }) {
  const [open, setOpen] = useState(false)
  const Icon = statusIcon[run.status] || CircleDashed
  const running = run.status === 'running'
  const duration = running ? formatDuration(run.started_at, new Date().toISOString(), zh) : formatDuration(run.started_at, run.finished_at, zh)
  const summary = (run.summary || '').trim(), long = summary.split('\n').length > 4 || summary.length > 280
  return <article className={`automation-run is-${run.status}`}>
    <header>
      <span className="automation-run-icon"><Icon size={16} className={running ? 'automation-spin' : undefined} aria-hidden="true" /></span>
      <b>{formatWhen(run.started_at, zh, true)}</b>
      {run.trigger !== 'schedule' && <em>{run.trigger === 'missed' ? (zh ? '补跑' : 'Catch-up') : (zh ? '手动' : 'Manual')}</em>}
      <span className={`automation-run-status is-${run.status}`}>{runStatusText(run.status, zh)}</span>
    </header>
    <div className="automation-run-meta">
      {duration && <span>{running ? (zh ? `已运行 ${duration}` : `Running for ${duration}`) : (zh ? `用时 ${duration}` : `Took ${duration}`)}</span>}
      {run.task_id && <button type="button" className="automation-link" onClick={() => openTask(run.task_id!)}>{zh ? '打开任务' : 'Open task'}<ExternalLink size={12} aria-hidden="true" /></button>}
      {run.exit_code !== undefined && run.exit_code !== 0 && <span>{zh ? `退出码 ${run.exit_code}` : `Exit ${run.exit_code}`}</span>}
      {!!run.notified?.length && <span>{zh ? `已通知${run.notified.map(item => item === 'feishu' ? '飞书' : '企业微信').join('、')}` : `Sent to ${run.notified.join(', ')}`}</span>}
      {!!run.cost_usd && <span className="automation-run-cost">{zh ? '本次开销' : 'Cost'} ${run.cost_usd.toFixed(2)}</span>}
    </div>
    {summary && !running && <div className={`automation-run-summary ${long && !open ? 'is-clamped' : ''}`}><MarkdownContent>{summary}</MarkdownContent></div>}
    {summary && !running && long && <button type="button" className="automation-link" onClick={() => setOpen(!open)}>{open ? (zh ? '收起' : 'Show less') : (zh ? '展开结果' : 'Show result')}</button>}
    {run.output && <details className="automation-run-output"><summary>{zh ? '命令输出' : 'Command output'}</summary><pre>{run.output}</pre></details>}
    {run.notify_error && <p className="automation-run-warning">{zh ? '通知没有发出：' : 'Notification failed: '}{run.notify_error}</p>}
  </article>
}
