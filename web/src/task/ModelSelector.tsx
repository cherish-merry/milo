import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { AlertTriangle, Check, ChevronDown, Cloud, LayoutGrid, Monitor, Pencil, RefreshCw, Search } from 'lucide-react'
import { request } from '../api'
import { isWindows } from '../platform'
import { ModelSettingsDialog, type ModelConfig, type Runtime } from './ModelSettings'
import { useDiscoveredModels, type DiscoveredModel } from './useDiscoveredModels'
import { InferenceServiceDialog, isServiceModel, serviceRuntime, useServiceModels, type ServiceModel } from './InferenceService'
import { runtimeReason, type RuntimeController, type RuntimeInfo } from './RuntimeSettings'
import { EffortPicker } from './EffortPicker'
import './model-catalog.css'

const draftKey = (runtime: string) => `milo.task.draft.model.${runtime}`
const effortKey = (runtime: string) => `milo.task.draft.effort.${runtime}`
function stored(key: string) { try { return localStorage.getItem(key) || '' } catch { return '' } }
function store(key: string, value: string) { try { if (value) localStorage.setItem(key, value); else localStorage.removeItem(key) } catch { /* Storage may be unavailable. */ } }
const emptyConfig = (runtime: string): ModelConfig => ({ runtime: runtime as Runtime, provider: 'native', base_url: '', model: '', has_api_key: false })

// 新任务按运行时各记一个模型草稿，并读取各运行时的自定义连接。
export function useTaskModels() {
  const [configs, setConfigs] = useState<ModelConfig[]>([])
  const [drafts, setDrafts] = useState<Record<string, string>>({}), [efforts, setEfforts] = useState<Record<string, string>>({})
  useEffect(() => {
    const abort = new AbortController()
    const timer = window.setTimeout(() => request<{ runtimes: ModelConfig[] }>('/api/model-settings', { signal: abort.signal }).then(value => {
      if (!abort.signal.aborted && Array.isArray(value.runtimes)) setConfigs(value.runtimes)
    }).catch(() => {}), 0)
    return () => { window.clearTimeout(timer); abort.abort() }
  }, [])
  function value(runtime: string) { return drafts[runtime] ?? stored(draftKey(runtime)) }
  function choose(runtime: string, model: string) {
    const next = model.trim()
    setDrafts(current => ({ ...current, [runtime]: next }))
    store(draftKey(runtime), next)
  }
  // 新任务的思考强度草稿按运行时各记一个；新建任务时一并发送（见 useTasks.send）。
  function effort(runtime: string) { return efforts[runtime] ?? stored(effortKey(runtime)) }
  function chooseEffort(runtime: string, value: string) {
    setEfforts(current => ({ ...current, [runtime]: value }))
    store(effortKey(runtime), value)
  }
  function save(config: ModelConfig) { setConfigs(items => [...items.filter(item => item.runtime !== config.runtime), config]) }
  return { configs, value, choose, effort, chooseEffort, save }
}
export type ModelController = ReturnType<typeof useTaskModels>

// 选择结果同时确定运行时和模型。推理服务模型的运行时由客户端决定（serviceRuntime），用户只选模型；
// 本机模型属于各自的运行时，用的是该运行时 CLI 的登录或自定义连接。
// effort 只在需要随模型一起改时给出：新模型不支持当前思考强度时为空串。
export type ModelChoice = { runtime: string; model: string; effort?: string }
type Source = 'all' | 'service' | 'local'
type Discovered = ReturnType<typeof useDiscoveredModels>

const fallbackName = (id: string) => id === 'codex' ? 'Codex' : id === 'claude-code' ? 'Claude Code' : id

function formatWindow(tokens?: number) {
  if (!tokens) return ''
  if (tokens >= 1_000_000) return `${+(tokens / 1_000_000).toFixed(1)}M`
  return `${Math.round(tokens / 1000)}K`
}

// 走 CLI 自身配置的模型在它要求的环境变量缺失时无法运行；自定义连接的模型不受影响。
function unavailable(model: DiscoveredModel, missingEnv: string) { return !!missingEnv && model.connection !== 'custom' }
const missingEnvNote = (name: string, zh: boolean) => zh ? `缺少环境变量 ${name}` : `Missing environment variable ${name}`

// 运行时默认模型（值为空）对应识别结果里的默认项；也接受 CLI 解析后的实际模型 ID。
// 本机模型直接显示解析后的完整模型名（如 ark/claude-opus-5-5），与 Codex 一致；「默认」项保留 CLI 的名称，避免和同名模型重复。
function localModelName(model: DiscoveredModel) {
  return model.value !== 'default' && model.resolved_model ? model.resolved_model : model.display_name
}

function localSelected(value: ModelChoice, runtime: string, model: DiscoveredModel, defaultModel: string) {
  if (isServiceModel(value.model) || value.runtime !== runtime) return false
  return value.model ? value.model === model.value || value.model === model.resolved_model : model.value === defaultModel
}

type RowProps = { id: string; name: string; selected: boolean; onSelect: () => void; model?: ServiceModel; note?: string; warning?: string; zh: boolean }
function ModelRow({ id, name, selected, onSelect, model, note, warning, zh }: RowProps) {
  // 可访问名称只用模型名，价格档、说明和窗口作为描述朗读。warning 表示这个模型现在无法运行，行不可选。
  return <button type="button" className="model-row" aria-pressed={selected} aria-label={name} aria-describedby={id} title={warning ? `${name} · ${warning}` : name} disabled={!!warning} onClick={onSelect}>
    <span className="model-row-main">
      <span className="model-row-title"><b>{name}</b>{model?.price && <span className="model-row-price" aria-hidden="true">{model.price}</span>}</span>
      {warning ? <small className="model-row-warning"><AlertTriangle size={12} aria-hidden="true" />{warning}</small> : (model?.description || note) && <small>{model?.description || note}</small>}
      <span id={id} hidden>{[warning, model?.price && (zh ? `价格档 ${model.price.length}` : `Price tier ${model.price.length}`), model?.description || note, model?.context_window && (zh ? `上下文 ${formatWindow(model.context_window)}` : `${formatWindow(model.context_window)} context`)].filter(Boolean).join('，')}</span>
    </span>
    <span className="model-row-meta">{model?.context_window ? <span title={zh ? '上下文窗口' : 'Context window'}>{formatWindow(model.context_window)}</span> : null}{selected && <Check size={16} aria-label={zh ? '已选择' : 'Selected'} />}</span>
  </button>
}

function Section({ title, label, actions, children }: { title: string; label: string; actions?: ReactNode; children: ReactNode }) {
  return <section aria-label={label}><h3><span>{title}</span>{actions && <span className="model-section-actions">{actions}</span>}</h3>{children}</section>
}

// 一个本机运行时的模型：各自识别，状态（未安装、未登录、版本不兼容）就地说明。
function RuntimeSection({ info, value, select, query, task, locked, lockNote, shared, configure, configKey, taskID, workspaceID, zh, refreshRuntimes, runtimesLoading }: { info: RuntimeInfo; value: ModelChoice; select: (choice: ModelChoice, efforts?: string[]) => void; query: string; task: boolean; locked: boolean; lockNote: string; shared?: Discovered; configure: () => void; configKey: string; taskID?: string; workspaceID?: string; zh: boolean; refreshRuntimes: () => void; runtimesLoading: boolean }) {
  const base = useId()
  const ready = info.available && info.task_capable
  const own = useDiscoveredModels(info.id, taskID, workspaceID, configKey, ready && !locked && !shared)
  const list = shared || own
  const rows = list.models.filter(model => !query || [model.display_name, model.value, model.resolved_model].some(field => field?.toLowerCase().includes(query)))
  const missing = !isServiceModel(value.model) && value.runtime === info.id && !!value.model && !list.loading && !list.models.some(model => localSelected(value, info.id, model, list.defaultModel))
  const name = info.name || fallbackName(info.id)
  // 每行都标出用哪条连接（本机配置或 Milo 自定义连接），各运行时一致，避免误以为同一份凭据。
  const custom = list.models.some(model => model.connection === 'custom')
  const connectionLabel = (model: DiscoveredModel) => !model.connection ? undefined : model.connection === 'custom' ? (zh ? 'Milo 自定义连接' : 'Milo custom connection') : (zh ? `本机 ${name} 配置` : `${name}'s own config`)
  const rowNote = (model: DiscoveredModel) => connectionLabel(model)
  const fix = isWindows ? (zh ? '在系统环境变量里设置后重新打开 Milo' : 'Set it in the system environment variables, then reopen Milo') : (zh ? '把它写进 ~/.zshrc 等 shell 配置后点刷新' : 'Export it in your shell profile, such as ~/.zshrc, then refresh')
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
        {list.missingEnv && <p className="model-catalog-note model-catalog-warning" role="status"><AlertTriangle size={14} aria-hidden="true" /><span>{zh ? `本机 ${name} 配置要求环境变量 ${list.missingEnv}，Milo 后端环境和登录 shell 里都没有，走本机配置的模型暂不可用。${fix}${custom ? '，或改用 Milo 自定义连接的模型' : ''}。` : `${name}'s own config needs the environment variable ${list.missingEnv}, which is in neither Milo's environment nor your login shell, so models on that config can't run. ${fix}${custom ? ', or use a model on the Milo custom connection' : ''}.`}</span></p>}
        {missing && <ModelRow id={`${base}-missing`} name={value.model} selected onSelect={() => select(value)} note={zh ? '当前模型 · 未在本次列表中发现' : 'Current model · not found in this list'} zh={zh} />}
        {rows.map((model, index) => <ModelRow key={model.value} id={`${base}-${index}`} name={localModelName(model)} selected={localSelected(value, info.id, model, list.defaultModel)} onSelect={() => select({ runtime: info.id, model: model.value }, model.efforts ?? [])} note={rowNote(model)} warning={unavailable(model, list.missingEnv) ? missingEnvNote(list.missingEnv, zh) : undefined} zh={zh} />)}
        {query && !rows.length && <p className="model-catalog-note">{zh ? '没有匹配的模型' : 'No matching models'}</p>}
      </>}
  </Section>
}

export function ModelSelector({ zh, runtimes, models, value, choose, effort, task = false, active = false, disabled, taskID, workspaceID }: { zh: boolean; runtimes: RuntimeController; models: ModelController; value: ModelChoice; choose: (choice: ModelChoice) => void; effort?: { value: string; choose: (effort: string) => void }; task?: boolean; active?: boolean; disabled: boolean; taskID?: string; workspaceID?: string }) {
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
  const label = usingService ? serviceSelection?.display_name || value.model.slice('service:'.length) : (localSelection && localModelName(localSelection)) || value.model || (zh ? '默认模型' : 'Default model')
  // 当前选中的模型现在无法运行时，发送前就在按钮上标出来。
  const warning = localSelection && unavailable(localSelection, current.missingEnv) ? missingEnvNote(current.missingEnv, zh) : ''
  useEffect(() => { if (!open) return; function outside(event: PointerEvent) { if (!root.current?.contains(event.target as Node)) setOpen(false) }; document.addEventListener('pointerdown', outside); return () => document.removeEventListener('pointerdown', outside) }, [open])
  useEffect(() => { if (disabled) { setOpen(false); setConnecting(false); setEditing('') } }, [disabled])
  function toggle() { if (!open) { setQuery(''); setSource('all') } setOpen(!open) }
  // efforts 是所选模型支持的思考强度：不支持当前档位时随模型一起清空；未知（undefined）时保持不变。
  function select(choice: ModelChoice, efforts?: string[]) {
    if (disabled) return
    const keep = !effort?.value || efforts === undefined || efforts.includes(effort.value)
    choose(effort && !keep ? { ...choice, effort: '' } : choice); setOpen(false); trigger.current?.focus()
  }
  // 没选模型时用的是 CLI 的默认模型：Claude Code 的目录里它叫 default。
  const effortModel = usingService ? undefined : localSelection ?? (!value.model ? current.models.find(model => model.value === 'default') : undefined)
  const efforts = effortModel?.efforts ?? []
  // 模型目录更新后当前档位不再受支持（例如换了 CLI 版本）：回到默认，避免把 CLI 不认的档位传下去。
  useEffect(() => { if (effort?.value && effortModel && !efforts.includes(effort.value) && !disabled) effort.choose('') }, [effort, effortModel, efforts, disabled])
  // 已有任务的会话属于它的运行时：只能在同一运行时的模型间切换，其他运行时不识别、不列出。
  const lockedTo = (id: string) => task && id !== value.runtime
  const runtimeLabel = currentInfo?.name || fallbackName(value.runtime)
  const lockNote = (what: string) => zh ? `这个任务由 ${runtimeLabel} 执行，${what}需要新建任务使用` : `This task runs on ${runtimeLabel}. Start a new task to use ${what}.`
  const needle = query.trim().toLowerCase()
  const serviceRows = service.models.filter(model => !needle || [model.display_name, model.id, model.description, model.group].some(field => field?.toLowerCase().includes(needle)))
  const hint = active ? (zh ? '正在执行，请先停止或等待本轮结束后切换模型。' : 'Wait for this turn to finish or stop execution before changing models.') : (zh ? '切换仅影响当前任务的下一轮执行，保留会话和已有成果。换模型后的第一次调用要把整段对话重新读一遍（不走缓存），对话越长越贵。' : 'Changes apply to the next turn of this task, preserving the session and existing results. The first call after a model change re-reads the whole conversation without the cache, so it costs more on long conversations.')
  const sources: { id: Source; label: string; icon: typeof Cloud }[] = [
    { id: 'all', label: zh ? '全部模型' : 'All models', icon: LayoutGrid },
    { id: 'service', label: zh ? 'Milo 推理服务' : 'Milo inference service', icon: Cloud },
    { id: 'local', label: zh ? '本机运行时' : 'Runtimes on this computer', icon: Monitor },
  ]
  const serviceTitle = zh ? 'Milo 推理服务' : 'Milo inference service'
  return <><div className="model-picker model-selector" ref={root} title={task ? hint : undefined} onKeyDown={event => { if (event.key === 'Escape') { event.stopPropagation(); setOpen(false); trigger.current?.focus() } }}>
    <button ref={trigger} type="button" className="model-trigger" disabled={disabled} aria-expanded={open} aria-label={warning ? (zh ? `选择模型（当前模型不可用：${warning}）` : `Choose model (current model unavailable: ${warning})`) : (zh ? '选择模型' : 'Choose model')} title={warning || undefined} onClick={toggle}>
      {usingService && <Cloud size={14} aria-hidden="true" />}{warning && <AlertTriangle className="model-trigger-warning" size={14} aria-hidden="true" />}<span>{label}</span>{!usingService && <small className="model-trigger-runtime">{runtimeLabel}</small>}<ChevronDown size={14} aria-hidden="true" />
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
              : !service.configured ? <button type="button" className="model-catalog-cta" onClick={() => { setOpen(false); setConnecting(true) }}><Cloud size={16} aria-hidden="true" /><span><b>{zh ? '连接推理服务' : 'Connect the inference service'}</b><small>{zh ? '使用团队共用的模型，不需要本机的 API key' : 'Use the team’s shared models without a local API key'}</small></span></button>
              : <>{serviceRows.map((model, index) => <ModelRow key={model.value} id={`${base}-service-${index}`} name={model.display_name} selected={value.model === model.value} onSelect={() => select({ runtime: serviceRuntime, model: model.value }, [])} model={model} zh={zh} />)}
                {needle && !serviceRows.length && <p className="model-catalog-note">{zh ? '没有匹配的模型' : 'No matching models'}</p>}</>}
          </Section>}
          {source !== 'service' && (runtimes.loading ? <p className="model-catalog-note" role="status">{zh ? '正在检测本机运行时…' : 'Detecting local runtimes…'}</p>
            : runtimes.error ? <p className="model-catalog-note" role="alert">{zh ? '无法检测本机运行时，请刷新重试。' : 'Could not detect local runtimes. Refresh to retry.'}</p>
            : runtimes.runtimes.filter(info => info.id !== serviceRuntime).map(info => <RuntimeSection key={info.id} info={info} value={value} select={select} query={needle} task={task} locked={lockedTo(info.id)} lockNote={lockNote(zh ? `${info.name || fallbackName(info.id)} 的模型` : `${info.name || fallbackName(info.id)} models`)} shared={info.id === value.runtime && !usingService ? current : undefined} configure={() => { setOpen(false); setEditing(info.id) }} configKey={configKey(info.id)} taskID={taskID} workspaceID={workspaceID} zh={zh} refreshRuntimes={runtimes.refresh} runtimesLoading={runtimes.loading} />))}
        </div>
      </div>
      <footer className="model-catalog-footer"><button type="button" onClick={() => { setOpen(false); setConnecting(true) }}><Cloud size={16} aria-hidden="true" />{service.configured ? (zh ? '推理服务设置' : 'Inference service settings') : (zh ? '连接推理服务' : 'Connect inference service')}</button></footer>
    </div>}
    {connecting && <InferenceServiceDialog zh={zh} close={() => setConnecting(false)} saved={result => {
      setConnecting(false); service.refresh()
      // 第一次连上时，新任务还在用运行时默认模型的话，改用服务推荐的模型，选完就能直接对话。
      if (!task && result.default_model && !value.model) choose({ runtime: serviceRuntime, model: result.default_model })
    }} />}
    {editing && !task && <ModelSettingsDialog config={models.configs.find(config => config.runtime === editing) || emptyConfig(editing)} zh={zh} close={() => setEditing('')} saved={next => { models.save(next); if (next.model) choose({ runtime: editing, model: next.model }); setEditing('') }} />}
  </div>
    {effort && efforts.length > 0 && <EffortPicker zh={zh} value={effort.value} efforts={efforts} defaultEffort={effortModel?.default_effort} choose={effort.choose} disabled={disabled} hint={task ? (zh ? '切换仅影响下一轮执行。' : 'Applies from the next turn.') : undefined} />}
  </>
}
