import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Check, ChevronDown, Cloud, LayoutGrid, Monitor, Pencil, RefreshCw, Search } from 'lucide-react'
import { request } from '../api'
import { ModelSettingsDialog, type ModelConfig, type Runtime } from './ModelSettings'
import { useDiscoveredModels, type DiscoveredModel } from './useDiscoveredModels'
import { InferenceServiceDialog, isServiceModel, serviceRuntime, useServiceModels, type ServiceModel } from './InferenceService'
import { runtimeReason, type RuntimeController, type RuntimeInfo } from './RuntimeSettings'
import './model-catalog.css'

const draftKey = (runtime: string) => `milo.task.draft.model.${runtime}`
function stored(runtime: string) { try { return localStorage.getItem(draftKey(runtime)) || '' } catch { return '' } }
const emptyConfig = (runtime: string): ModelConfig => ({ runtime: runtime as Runtime, provider: 'native', base_url: '', model: '', has_api_key: false })

// 新任务按运行时各记一个模型草稿，并读取各运行时的自定义连接。
export function useTaskModels() {
  const [configs, setConfigs] = useState<ModelConfig[]>([])
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  useEffect(() => {
    const abort = new AbortController()
    const timer = window.setTimeout(() => request<{ runtimes: ModelConfig[] }>('/api/model-settings', { signal: abort.signal }).then(value => {
      if (!abort.signal.aborted && Array.isArray(value.runtimes)) setConfigs(value.runtimes)
    }).catch(() => {}), 0)
    return () => { window.clearTimeout(timer); abort.abort() }
  }, [])
  function value(runtime: string) { return drafts[runtime] ?? stored(runtime) }
  function choose(runtime: string, model: string) {
    const next = model.trim()
    setDrafts(current => ({ ...current, [runtime]: next }))
    try { if (next) localStorage.setItem(draftKey(runtime), next); else localStorage.removeItem(draftKey(runtime)) } catch { /* Storage may be unavailable. */ }
  }
  function save(config: ModelConfig) { setConfigs(items => [...items.filter(item => item.runtime !== config.runtime), config]) }
  return { configs, value, choose, save }
}
export type ModelController = ReturnType<typeof useTaskModels>

// 选择结果同时确定运行时和模型。推理服务模型的运行时由客户端决定（serviceRuntime），用户只选模型；
// 本机模型属于各自的运行时，用的是该运行时 CLI 的登录或自定义连接。
export type ModelChoice = { runtime: string; model: string }
type Source = 'all' | 'service' | 'local'
type Discovered = ReturnType<typeof useDiscoveredModels>

const fallbackName = (id: string) => id === 'codex' ? 'Codex' : id === 'claude-code' ? 'Claude Code' : id

function formatWindow(tokens?: number) {
  if (!tokens) return ''
  if (tokens >= 1_000_000) return `${+(tokens / 1_000_000).toFixed(1)}M`
  return `${Math.round(tokens / 1000)}K`
}

// 运行时默认模型（值为空）对应识别结果里的默认项；也接受 CLI 解析后的实际模型 ID。
function localSelected(value: ModelChoice, runtime: string, model: DiscoveredModel, defaultModel: string) {
  if (isServiceModel(value.model) || value.runtime !== runtime) return false
  return value.model ? value.model === model.value || value.model === model.resolved_model : model.value === defaultModel
}

type RowProps = { id: string; name: string; selected: boolean; onSelect: () => void; model?: ServiceModel; note?: string; zh: boolean }
function ModelRow({ id, name, selected, onSelect, model, note, zh }: RowProps) {
  // 可访问名称只用模型名，价格档、说明和窗口作为描述朗读。
  return <button type="button" className="model-row" aria-pressed={selected} aria-label={name} aria-describedby={id} title={name} onClick={onSelect}>
    <span className="model-row-main">
      <span className="model-row-title"><b>{name}</b>{model?.price && <span className="model-row-price" aria-hidden="true">{model.price}</span>}</span>
      {(model?.description || note) && <small>{model?.description || note}</small>}
      <span id={id} hidden>{[model?.price && (zh ? `价格档 ${model.price.length}` : `Price tier ${model.price.length}`), model?.description || note, model?.context_window && (zh ? `上下文 ${formatWindow(model.context_window)}` : `${formatWindow(model.context_window)} context`)].filter(Boolean).join('，')}</span>
    </span>
    <span className="model-row-meta">{model?.context_window ? <span title={zh ? '上下文窗口' : 'Context window'}>{formatWindow(model.context_window)}</span> : null}{selected && <Check size={16} aria-label={zh ? '已选择' : 'Selected'} />}</span>
  </button>
}

function Section({ title, label, actions, children }: { title: string; label: string; actions?: ReactNode; children: ReactNode }) {
  return <section aria-label={label}><h3><span>{title}</span>{actions && <span className="model-section-actions">{actions}</span>}</h3>{children}</section>
}

// 一个本机运行时的模型：各自识别，状态（未安装、未登录、版本不兼容）就地说明。
function RuntimeSection({ info, value, select, query, task, locked, lockNote, shared, configure, configKey, taskID, workspaceID, zh, refreshRuntimes, runtimesLoading }: { info: RuntimeInfo; value: ModelChoice; select: (choice: ModelChoice) => void; query: string; task: boolean; locked: boolean; lockNote: string; shared?: Discovered; configure: () => void; configKey: string; taskID?: string; workspaceID?: string; zh: boolean; refreshRuntimes: () => void; runtimesLoading: boolean }) {
  const base = useId()
  const ready = info.available && info.task_capable
  const own = useDiscoveredModels(info.id, taskID, workspaceID, configKey, ready && !locked && !shared)
  const list = shared || own
  const rows = list.models.filter(model => !query || [model.display_name, model.value, model.resolved_model].some(field => field?.toLowerCase().includes(query)))
  const missing = !isServiceModel(value.model) && value.runtime === info.id && !!value.model && !list.loading && !list.models.some(model => localSelected(value, info.id, model, list.defaultModel))
  const name = info.name || fallbackName(info.id)
  const actions = locked ? undefined : <>
    {!task && ready && <button type="button" aria-label={zh ? `配置 ${name} 自定义模型` : `Configure a custom ${name} model`} title={zh ? '配置自定义模型' : 'Configure custom model'} onClick={configure}><Pencil size={13} /></button>}
    <button type="button" aria-label={zh ? `刷新 ${name} 模型` : `Refresh ${name} models`} title={zh ? '刷新' : 'Refresh'} disabled={list.loading || runtimesLoading} onClick={() => { if (ready) list.refresh(); else refreshRuntimes() }}><RefreshCw size={13} /></button>
  </>
  return <Section title={`${name} · ${zh ? '本机' : 'local'}`} label={zh ? `${name}（本机）` : `${name} on this computer`} actions={actions}>
    {locked ? <p className="model-catalog-note">{lockNote}</p>
      : !ready ? <p className="model-catalog-note">{runtimeReason(info, zh)}</p>
      : list.loading ? <p className="model-catalog-note" role="status">{zh ? '正在读取本地模型…' : 'Reading local models…'}</p>
      : list.failed ? <p className="model-catalog-note" role="alert">{zh ? '无法读取本地模型，请刷新重试。当前选择未改变。' : 'Could not read local models. Refresh to retry. Your selection is unchanged.'}</p>
      : <>
        {missing && <ModelRow id={`${base}-missing`} name={value.model} selected onSelect={() => select(value)} note={zh ? '当前模型 · 未在本次列表中发现' : 'Current model · not found in this list'} zh={zh} />}
        {rows.map((model, index) => <ModelRow key={model.value} id={`${base}-${index}`} name={model.display_name} selected={localSelected(value, info.id, model, list.defaultModel)} onSelect={() => select({ runtime: info.id, model: model.value })} note={model.resolved_model && model.resolved_model !== model.display_name ? model.resolved_model : undefined} zh={zh} />)}
        {query && !rows.length && <p className="model-catalog-note">{zh ? '没有匹配的模型' : 'No matching models'}</p>}
      </>}
  </Section>
}

export function ModelSelector({ zh, runtimes, models, value, choose, task = false, active = false, disabled, taskID, workspaceID }: { zh: boolean; runtimes: RuntimeController; models: ModelController; value: ModelChoice; choose: (choice: ModelChoice) => void; task?: boolean; active?: boolean; disabled: boolean; taskID?: string; workspaceID?: string }) {
  const [open, setOpen] = useState(false), [connecting, setConnecting] = useState(false), [editing, setEditing] = useState('')
  const [source, setSource] = useState<Source>('all'), [query, setQuery] = useState('')
  const root = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null), base = useId()
  const service = useServiceModels()
  const usingService = isServiceModel(value.model)
  const configKey = (id: string) => { const config = models.configs.find(item => item.runtime === id); return JSON.stringify([config?.provider, config?.base_url, config?.model]) }
  // 当前本机运行时的模型识别同时供按钮名称和菜单使用，不重复启动 CLI。
  const currentInfo = runtimes.runtimes.find(item => item.id === value.runtime)
  const current = useDiscoveredModels(value.runtime, taskID, workspaceID, configKey(value.runtime), !usingService && !!currentInfo?.available && !!currentInfo.task_capable)
  const serviceSelection = usingService ? service.models.find(model => model.value === value.model) : undefined
  const localSelection = usingService ? undefined : current.models.find(model => localSelected(value, value.runtime, model, current.defaultModel))
  const label = usingService ? serviceSelection?.display_name || value.model.slice('service:'.length) : localSelection?.display_name || value.model || (zh ? '默认模型' : 'Default model')
  useEffect(() => { if (!open) return; function outside(event: PointerEvent) { if (!root.current?.contains(event.target as Node)) setOpen(false) }; document.addEventListener('pointerdown', outside); return () => document.removeEventListener('pointerdown', outside) }, [open])
  useEffect(() => { if (disabled) { setOpen(false); setConnecting(false); setEditing('') } }, [disabled])
  function toggle() { if (!open) { setQuery(''); setSource('all') } setOpen(!open) }
  function select(choice: ModelChoice) { if (disabled) return; choose(choice); setOpen(false); trigger.current?.focus() }
  // 已有任务的会话属于它的运行时：只能在同一运行时的模型间切换，其他运行时不识别、不列出。
  const lockedTo = (id: string) => task && id !== value.runtime
  const runtimeLabel = currentInfo?.name || fallbackName(value.runtime)
  const lockNote = (what: string) => zh ? `这个任务由 ${runtimeLabel} 执行，${what}需要新建任务使用` : `This task runs on ${runtimeLabel}. Start a new task to use ${what}.`
  const needle = query.trim().toLowerCase()
  const serviceRows = service.models.filter(model => !needle || [model.display_name, model.id, model.description, model.group].some(field => field?.toLowerCase().includes(needle)))
  const hint = active ? (zh ? '正在执行，请先停止或等待本轮结束后切换模型。' : 'Wait for this turn to finish or stop execution before changing models.') : (zh ? '切换仅影响当前任务的下一轮执行，保留会话和已有成果。' : 'Changes apply to the next turn of this task, preserving the session and existing results.')
  const sources: { id: Source; label: string; icon: typeof Cloud }[] = [
    { id: 'all', label: zh ? '全部模型' : 'All models', icon: LayoutGrid },
    { id: 'service', label: zh ? 'Milo 推理服务' : 'Milo inference service', icon: Cloud },
    { id: 'local', label: zh ? '本机运行时' : 'Runtimes on this computer', icon: Monitor },
  ]
  const serviceTitle = zh ? 'Milo 推理服务' : 'Milo inference service'
  return <div className="model-picker model-selector" ref={root} title={task ? hint : undefined} onKeyDown={event => { if (event.key === 'Escape') { event.stopPropagation(); setOpen(false); trigger.current?.focus() } }}>
    <button ref={trigger} type="button" className="model-trigger" disabled={disabled} aria-expanded={open} aria-label={zh ? '选择模型' : 'Choose model'} onClick={toggle}>
      {usingService && <Cloud size={14} aria-hidden="true" />}<span>{label}</span>{!usingService && <small className="model-trigger-runtime">{runtimeLabel}</small>}<ChevronDown size={14} aria-hidden="true" />
    </button>
    {open && !disabled && <div className="model-menu model-catalog" aria-label={zh ? '模型' : 'Models'}>
      <label className="model-catalog-search"><Search size={16} aria-hidden="true" /><input autoFocus value={query} onChange={event => setQuery(event.target.value)} placeholder={zh ? '搜索模型…' : 'Search models…'} aria-label={zh ? '搜索模型' : 'Search models'} /></label>
      <div className="model-catalog-body">
        <nav className="model-sources" aria-label={zh ? '模型来源' : 'Model sources'}>{sources.map(item => <button type="button" key={item.id} aria-pressed={source === item.id} aria-label={item.label} title={item.label} onClick={() => setSource(item.id)}><item.icon size={18} aria-hidden="true" /></button>)}</nav>
        <div className="model-catalog-list">
          {source !== 'local' && <Section title={serviceTitle} label={serviceTitle} actions={service.configured && !lockedTo(serviceRuntime) ? <button type="button" aria-label={zh ? '刷新推理服务模型' : 'Refresh service models'} title={zh ? '刷新' : 'Refresh'} disabled={service.loading} onClick={service.refresh}><RefreshCw size={13} /></button> : undefined}>
            {lockedTo(serviceRuntime) ? <p className="model-catalog-note">{lockNote(zh ? '推理服务的模型' : 'inference service models')}</p>
              : service.loading ? <p className="model-catalog-note" role="status">{zh ? '正在读取推理服务的模型…' : 'Loading service models…'}</p>
              : service.error ? <p className="model-catalog-note" role="alert">{service.error}</p>
              : !service.configured && !service.managed ? <button type="button" className="model-catalog-cta" onClick={() => { setOpen(false); setConnecting(true) }}><Cloud size={16} aria-hidden="true" /><span><b>{zh ? '连接推理服务' : 'Connect the inference service'}</b><small>{zh ? '使用团队共用的模型，不需要本机登录或 API key' : 'Use the team’s shared models without a local sign-in or API key'}</small></span></button>
              : <>{serviceRows.map((model, index) => <ModelRow key={model.value} id={`${base}-service-${index}`} name={model.display_name} selected={value.model === model.value} onSelect={() => select({ runtime: serviceRuntime, model: model.value })} model={model} zh={zh} />)}
                {needle && !serviceRows.length && <p className="model-catalog-note">{zh ? '没有匹配的模型' : 'No matching models'}</p>}</>}
          </Section>}
          {source !== 'service' && (runtimes.loading ? <p className="model-catalog-note" role="status">{zh ? '正在检测本机运行时…' : 'Detecting local runtimes…'}</p>
            : runtimes.error ? <p className="model-catalog-note" role="alert">{zh ? '无法检测本机运行时，请刷新重试。' : 'Could not detect local runtimes. Refresh to retry.'}</p>
            : runtimes.runtimes.filter(info => info.id !== serviceRuntime).map(info => <RuntimeSection key={info.id} info={info} value={value} select={select} query={needle} task={task} locked={lockedTo(info.id)} lockNote={lockNote(zh ? `${info.name || fallbackName(info.id)} 的模型` : `${info.name || fallbackName(info.id)} models`)} shared={info.id === value.runtime && !usingService ? current : undefined} configure={() => { setOpen(false); setEditing(info.id) }} configKey={configKey(info.id)} taskID={taskID} workspaceID={workspaceID} zh={zh} refreshRuntimes={runtimes.refresh} runtimesLoading={runtimes.loading} />))}
        </div>
      </div>
      {!service.managed && <footer className="model-catalog-footer"><button type="button" onClick={() => { setOpen(false); setConnecting(true) }}><Cloud size={16} aria-hidden="true" />{service.configured ? (zh ? '推理服务设置' : 'Inference service settings') : (zh ? '连接推理服务' : 'Connect inference service')}</button></footer>}
    </div>}
    {connecting && <InferenceServiceDialog zh={zh} close={() => setConnecting(false)} saved={result => {
      setConnecting(false); service.refresh()
      // 第一次连上时，新任务还在用运行时默认模型的话，改用服务推荐的模型，选完就能直接对话。
      if (!task && result.default_model && !value.model) choose({ runtime: serviceRuntime, model: result.default_model })
    }} />}
    {editing && !task && <ModelSettingsDialog config={models.configs.find(config => config.runtime === editing) || emptyConfig(editing)} zh={zh} close={() => setEditing('')} saved={next => { models.save(next); if (next.model) choose({ runtime: editing, model: next.model }); setEditing('') }} />}
  </div>
}
